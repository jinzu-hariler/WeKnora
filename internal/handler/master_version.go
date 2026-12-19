package handler

import (
	"context"
	"crypto/md5" // Same content identifier as the knowledge upload service.
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/application/service"
	mv "github.com/Tencent/WeKnora/internal/masterversion"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/Tencent/WeKnora/internal/utils"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func revisionError(c *gin.Context, status int, message string) {
	c.JSON(status, gin.H{"success": false, "message": message})
}

func revisionKB(c *gin.Context) *types.KnowledgeBase {
	grant, ok := middleware.KBAccessFromContext(c)
	if ok && grant.KnowledgeBase != nil {
		kb := grant.KnowledgeBase
		pinned := strings.TrimSpace(os.Getenv("MASTER_KB_ID"))
		if kb.ID == c.Param("id") && grant.EffectiveTenantID == kb.TenantID && !kb.IsTemporary && kb.Type == "document" &&
			((pinned == "" && kb.Name == "总库") || (pinned != "" && pinned == kb.ID)) {
			return kb
		}
	}
	revisionError(c, 403, "无权访问此总库")
	return nil
}

func archiveSource(db *gorm.DB, kb *types.KnowledgeBase, id string, lock bool) (types.Knowledge, error) {
	var k types.Knowledge
	q := db.Where("tenant_id=? AND knowledge_base_id=? AND id=? AND type=? AND file_path <> ''", kb.TenantID, kb.ID, id, "file")
	if lock {
		q = q.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	err := q.Take(&k).Error
	if err == nil && k.ParseStatus == types.ParseStatusDeleting {
		return k, gorm.ErrRecordNotFound
	}
	return k, err
}

func (h *DocumentLibraryHandler) MasterHistory(c *gin.Context) {
	kb := revisionKB(c)
	if kb == nil {
		return
	}
	db := h.db.WithContext(c.Request.Context())
	id := c.Param("doc")
	if _, err := archiveSource(db, kb, id, false); err != nil {
		revisionError(c, 404, "找不到总库原件")
		return
	}
	history, err := mv.Load(db, kb.TenantID, kb.ID, id, false)
	if err != nil {
		revisionError(c, 500, "无法读取版本记录")
		return
	}
	c.JSON(200, gin.H{"success": true, "data": history})
}

func (h *DocumentLibraryHandler) MasterStatuses(c *gin.Context) {
	kb := revisionKB(c)
	if kb == nil {
		return
	}
	var input struct {
		IDs []string `json:"ids" binding:"required,min=1,max=200,dive,required,max=36"`
	}
	if c.ShouldBindJSON(&input) != nil {
		revisionError(c, 400, "请检查文件列表")
		return
	}
	states, err := mv.Statuses(h.db.WithContext(c.Request.Context()), kb.TenantID, kb.ID, input.IDs, time.Now())
	if err != nil {
		revisionError(c, 500, "无法读取版本状态")
		return
	}
	c.JSON(200, gin.H{"success": true, "data": states})
}

func newRevision(k types.Knowledge, scope mv.Scope, number int, parent, actor, note string) mv.Revision {
	return mv.Revision{Scope: scope, KnowledgeID: k.ID, Version: number, PreviousID: parent, FileName: k.FileName,
		FileHash: k.FileHash, FileSize: k.FileSize, Actor: actor, Note: note, CreatedAt: time.Now().UTC()}
}

func (h *DocumentLibraryHandler) DecideMasterVersion(c *gin.Context) {
	kb := revisionKB(c)
	if kb == nil {
		return
	}
	actor := c.GetString(types.UserIDContextKey.String())
	if actor == "" {
		revisionError(c, 403, "请以用户身份确认版本")
		return
	}
	var cmd mv.Command
	if c.ShouldBindJSON(&cmd) != nil {
		revisionError(c, 400, "请检查操作及生效时间")
		return
	}
	id := c.Param("doc")
	err := h.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		if cmd.Action == "enroll" {
			k, err := archiveSource(tx, kb, id, true)
			if err != nil {
				return err
			}
			if k.ParseStatus != "completed" || k.Channel == "master_archive" {
				return mv.ErrConflict
			}
			scope := mv.Scope{TenantID: kb.TenantID, KBID: kb.ID, FamilyID: id}
			first := newRevision(k, scope, 1, "", actor, "")
			if err := tx.Create(&first).Error; err != nil {
				return mv.ErrConflict
			}
			return tx.Create(&mv.Decision{Scope: scope, Seq: 1, Version: 1, Action: "enroll", Actor: actor,
				CreatedAt: first.CreatedAt, EffectiveAt: first.CreatedAt}).Error
		}
		history, err := mv.Load(tx, kb.TenantID, kb.ID, id, true)
		if err != nil {
			return err
		}
		event, err := history.Decide(cmd, actor, time.Now().UTC())
		if err != nil {
			return err
		}
		target := history.Versions[event.Version-1]
		k, err := archiveSource(tx, kb, target.KnowledgeID, true)
		if err != nil {
			return err
		}
		if k.FileHash != target.FileHash {
			return mv.ErrConflict
		}
		return tx.Create(&event).Error
	})
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			revisionError(c, 404, "找不到版本原件")
			return
		}
		if errors.Is(err, mv.ErrConflict) {
			revisionError(c, 409, err.Error())
			return
		}
		revisionError(c, 400, "无法确认版本，请核对生效时间、操作原因和当前状态")
		return
	}
	h.MasterHistory(c)
}

func (h *DocumentLibraryHandler) revisionStorage(ctx context.Context, kb *types.KnowledgeBase) (interfaces.FileService, error) {
	tenant, err := h.tenantService.GetTenantByID(ctx, kb.TenantID)
	if err != nil || tenant == nil {
		return nil, errors.New("tenant not found")
	}
	backend := ""
	if kb.StorageBackendID != nil {
		backend = *kb.StorageBackendID
	}
	if h.storageResolver != nil {
		svc, _, err := h.storageResolver.ResolveFileService(ctx, tenant, backend, kb.GetStorageProvider(), os.Getenv("LOCAL_STORAGE_BASE_DIR"))
		if err != nil {
			return nil, err
		}
		if svc != nil {
			return svc, nil
		}
	}
	if backend != "" || h.fileService == nil {
		return nil, errors.New("storage not available")
	}
	return h.fileService, nil
}

// A revision is a distinct, non-indexed knowledge file. Never replace, touch
// or enqueue the previous knowledge, even for byte-identical submissions.
func (h *DocumentLibraryHandler) UploadMasterVersion(c *gin.Context) {
	kb := revisionKB(c)
	if kb == nil {
		return
	}
	id := c.Param("doc")
	actor := c.GetString(types.UserIDContextKey.String())
	if actor == "" {
		revisionError(c, 403, "请以用户身份上传版本")
		return
	}
	ctx := c.Request.Context()
	db := h.db.WithContext(ctx)
	initial := id == ""
	var source types.Knowledge
	if !initial {
		var err error
		source, err = archiveSource(db, kb, id, false)
		if err != nil {
			revisionError(c, 404, "找不到原件")
			return
		}
	}
	limit := min(utils.GetMaxFileSizeMB()<<20, int64(maxDocumentLibraryUploadSize))
	limitUploadBody(c, limit)
	file, err := c.FormFile("file")
	if err != nil || file.Size <= 0 || file.Size > limit {
		revisionError(c, 400, "文件为空或超过大小限制")
		return
	}
	name, ok := utils.ValidateInput(file.Filename)
	ext := utils.NormalizeImportExtension(filepath.Ext(name))
	if !ok || strings.ContainsAny(name, "/\\") || !utils.IsSupportedImportExtension(ext) || service.IsVideoType(ext) || service.ValidateJSONUploadContent(name, file) != nil {
		revisionError(c, 400, "文件名、内容或格式不受支持")
		return
	}
	note := strings.TrimSpace(c.PostForm("note"))
	expected := 0
	var tags []string
	if initial {
		raw := c.PostForm("folder")
		if raw != types.NormalizeKnowledgeFolderPath(raw) {
			revisionError(c, 400, "目录路径无效")
			return
		}
		source.FolderPath = raw
		if list := c.PostForm("tag_ids"); list != "" {
			tags = strings.Split(list, ",")
		}
		if len(tags) > 100 {
			revisionError(c, 400, "标签过多")
			return
		}
	} else {
		expected, err = strconv.Atoi(c.PostForm("latest"))
	}
	if err != nil || (!initial && expected < 1) || len([]rune(note)) > 500 {
		revisionError(c, 400, "请核对版本号和变更说明")
		return
	}
	f, err := file.Open()
	if err != nil {
		revisionError(c, 400, "文件读取失败")
		return
	}
	digest := md5.New()
	_, err = io.Copy(digest, f)
	f.Close()
	if err != nil {
		revisionError(c, 400, "文件读取失败")
		return
	}
	storage, err := h.revisionStorage(ctx, kb)
	if err != nil {
		revisionError(c, 502, "无法连接总库存储")
		return
	}
	k := types.Knowledge{ID: uuid.NewString(), TenantID: kb.TenantID, KnowledgeBaseID: kb.ID, Type: "file", Channel: "master_archive",
		Title: name, FileName: name, FileType: ext, FileSize: file.Size, FileHash: fmt.Sprintf("%x", digest.Sum(nil)), StorageSize: file.Size,
		FolderPath: source.FolderPath, EmbeddingModelID: kb.EmbeddingModelID, ParseStatus: "draft", EnableStatus: "disabled"}
	k.FilePath, err = storage.SaveFile(ctx, file, k.TenantID, k.ID)
	if err != nil {
		revisionError(c, 502, "版本原件保存失败")
		return
	}
	var duplicate types.Knowledge
	err = db.Transaction(func(tx *gorm.DB) error {
		scope := mv.Scope{TenantID: kb.TenantID, KBID: kb.ID, FamilyID: k.ID}
		previous := ""
		if !initial {
			history, err := mv.Load(tx, kb.TenantID, kb.ID, id, true)
			if err != nil {
				return err
			}
			if len(history.Versions) != expected {
				return mv.ErrConflict
			}
			previous = history.Versions[expected-1].KnowledgeID
			if previous != c.PostForm("previous_id") {
				return mv.ErrConflict
			}
			scope = history.Scope
		}
		quota := tx.Model(&types.Tenant{}).Where("id=? AND (storage_quota<=0 OR storage_used+?<=storage_quota)", kb.TenantID, k.FileSize).
			UpdateColumn("storage_used", gorm.Expr("storage_used+?", k.FileSize))
		if quota.Error != nil {
			return quota.Error
		}
		if quota.RowsAffected != 1 {
			return errArchiveQuota
		}
		// The tenant quota update serializes concurrent first uploads. Never
		// silently add byte-identical duplicates as separate families.
		if initial {
			q := tx.Model(&types.Knowledge{}).Select("id").Where("tenant_id=? AND knowledge_base_id=? AND type=? AND file_hash=?", kb.TenantID, kb.ID, "file", k.FileHash).Limit(1).Find(&duplicate)
			if q.Error != nil {
				return q.Error
			}
			if q.RowsAffected > 0 {
				return errDuplicateMaster
			}
		}
		if err := tx.Create(&k).Error; err != nil {
			return err
		}
		if len(tags) > 0 {
			var count int64
			if err := tx.Model(&types.KnowledgeTag{}).Where("tenant_id=? AND knowledge_base_id=? AND id IN ?", kb.TenantID, kb.ID, tags).Count(&count).Error; err != nil {
				return err
			}
			if count != int64(len(tags)) {
				return errMasterTags
			}
			links := make([]types.KnowledgeTagRelation, 0, len(tags))
			for _, tag := range tags {
				links = append(links, types.KnowledgeTagRelation{KnowledgeID: k.ID, TagID: tag})
			}
			if err := tx.Create(&links).Error; err != nil {
				return err
			}
		}
		revision := newRevision(k, scope, expected+1, previous, actor, note)
		return tx.Create(&revision).Error
	})
	if err != nil {
		_ = storage.DeleteFile(context.WithoutCancel(ctx), k.FilePath)
		if errors.Is(err, mv.ErrConflict) {
			revisionError(c, 409, err.Error())
			return
		}
		if errors.Is(err, errDuplicateMaster) {
			c.JSON(409, gin.H{"success": false, "code": "duplicate_file", "message": err.Error(), "data": gin.H{"id": duplicate.ID}})
			return
		}
		if errors.Is(err, errArchiveQuota) || errors.Is(err, errMasterTags) {
			revisionError(c, 400, err.Error())
			return
		}
		revisionError(c, 500, "保存版本失败，请刷新后重试")
		return
	}
	if initial {
		c.JSON(200, gin.H{"success": true, "data": gin.H{"id": k.ID, "parse_status": k.ParseStatus}})
		return
	}
	h.MasterHistory(c)
}

var errDuplicateMaster = errors.New("已有相同文件，请在版本历史中上传新版本")
var errMasterTags = errors.New("总库标签无效")
var errArchiveQuota = errors.New("总库存储空间不足")

// Only extract on demand for preview and comparison. No embedding, summary,
// Wiki or distribution tasks are started by a draft upload.
func (h *DocumentLibraryHandler) MasterVersionText(c *gin.Context) {
	kb := revisionKB(c)
	if kb == nil {
		return
	}
	ctx := c.Request.Context()
	k, err := archiveSource(h.db.WithContext(ctx), kb, c.Param("doc"), false)
	if err != nil {
		revisionError(c, 404, "找不到原件")
		return
	}
	if k.FileSize > maxDocumentLibraryUploadSize {
		revisionError(c, 413, "原件过大，请下载查看")
		return
	}
	reader, name, err := h.knowledgeService.GetKnowledgeFile(ctx, k.ID)
	if err != nil {
		revisionError(c, 404, "无法读取原件")
		return
	}
	defer reader.Close()
	data, err := io.ReadAll(io.LimitReader(reader, maxDocumentLibraryUploadSize+1))
	if err != nil || len(data) > maxDocumentLibraryUploadSize {
		revisionError(c, 422, "无法读取原件")
		return
	}
	var text string
	switch strings.ToLower(filepath.Ext(name)) {
	case ".md", ".txt", ".csv", ".json":
		text = string(data)
	default:
		text, err = h.readDocument(c, name, data)
	}
	if err != nil || strings.TrimSpace(text) == "" {
		revisionError(c, 422, "无法提取正文，请下载原件查看")
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": text})
}
