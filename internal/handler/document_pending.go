package handler

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// Pending originals have no document ID, searchable text, route or KB link.
// Only an explicit decision moves the object into the version transaction.
type pendingUpload struct {
	SourceKey  string             `json:"-" gorm:"size:64;not null;default:''"`
	SourceInfo string             `json:"-" gorm:"type:text;not null;default:''"`
	Comparison *pendingComparison `gorm:"serializer:json;type:text" json:"comparison,omitempty"`
	Preview    string             `json:"-"`
	ID         string             `gorm:"primaryKey" json:"id"`
	TenantID   uint64             `gorm:"uniqueIndex:pending_digest" json:"-"`
	CreatedBy  string             `json:"-"`
	FileName   string             `json:"file_name"`
	FolderPath string             `json:"folder_path"`
	FileHash   string             `gorm:"uniqueIndex:pending_digest" json:"file_hash"`
	FileSize   int64              `json:"file_size"`
	ObjectPath string             `json:"-"`
	Skipped    bool               `json:"-"`
	CreatedAt  time.Time          `json:"created_at"`
}

func (pendingUpload) TableName() string { return "document_library_pending" }

var errReviewRequired = errors.New("pending upload requires a current review")

func consumePending(tx *gorm.DB, tenant uint64, hash string, pending *pendingUpload) error {
	q := tx.Where("tenant_id=? AND file_hash=? AND skipped=?", tenant, hash, false)
	if pending != nil {
		result := q.Where("id=?", pending.ID).Delete(&pendingUpload{})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return errReviewRequired
		}
		return nil
	}
	var count int64
	if err := q.Model(&pendingUpload{}).Count(&count).Error; err != nil {
		return err
	}
	if count != 0 {
		return errReviewRequired
	}
	return nil
}

func (h *DocumentLibraryHandler) pendingDB(c *gin.Context) *gorm.DB {
	if !libraryEditor(c) {
		revisionError(c, 403, "仅本空间文档编辑者可处理待核验原件")
		return nil
	}
	c.Header("Cache-Control", "no-store")
	return h.db.WithContext(c.Request.Context()).Where("tenant_id=? AND skipped=?", documentLibraryTenant(c), false)
}

func (h *DocumentLibraryHandler) ListPendingUploads(c *gin.Context) {
	db := h.pendingDB(c)
	if db == nil {
		return
	}
	rows := []pendingUpload{}
	if db.Omit("Preview").Order("created_at,id").Find(&rows).Error != nil {
		revisionError(c, 500, "待核验列表读取失败")
		return
	}
	c.JSON(200, gin.H{"success": true, "data": rows})
}

func (h *DocumentLibraryHandler) StageLibraryUpload(c *gin.Context) {
	if h.pendingDB(c) == nil {
		return
	}
	name, body, ok := libraryUploadBody(c)
	if !ok {
		return
	}
	folder, ok := libraryFolder(c.PostForm("folder"))
	if !ok {
		revisionError(c, 400, "目录无效")
		return
	}
	row, status, err := h.stageLibraryBody(c, name, body, libraryWrite{folder: folder})
	if err != nil {
		revisionError(c, status, err.Error())
		return
	}
	libraryAuditTarget(c, row.ID, 0)
	c.JSON(200, gin.H{"success": true, "data": row})
}

func (h *DocumentLibraryHandler) stageLibraryBody(c *gin.Context, name string, body []byte, in libraryWrite) (*pendingUpload, int, error) {
	tenant := documentLibraryTenant(c)
	ctx := c.Request.Context()
	hash := libraryHash(body)
	storage, err := documentLibraryFileService(c, tenant, "", h.fileService, h.tenantService, h.storageResolver)
	if err != nil {
		return nil, 502, errors.New("无法连接文档存储")
	}
	row := pendingUpload{ID: uuid.NewString(), TenantID: tenant, CreatedBy: types.CallerFromContext(ctx).UserID,
		SourceKey: in.sourceKey, SourceInfo: in.sourceInfo,
		FileName: name, FolderPath: in.folder, FileHash: hash, FileSize: int64(len(body))}
	// Register the object outside the transaction (the storage catalog also uses the DB).
	path, err := storage.SaveBytes(ctx, body, tenant, "doclib-pending-"+row.ID+".bin", false)
	if err != nil {
		return nil, 502, errors.New("待核验原件保存失败，请重试")
	}
	row.ObjectPath = path
	// Store only server-computed scores. A lookup failure must never lose the original.
	row.Comparison, row.Preview, _ = h.compareLibraryBody(c, name, body, &in)
	err = h.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := recheckLibrary(c, tx, types.OrgRoleEditor); err != nil {
			return err
		}
		if tx.Dialector.Name() == "postgres" {
			if err := tx.Exec("SELECT pg_advisory_xact_lock(hashtextextended(?, 0))", fmt.Sprint(tenant, ":file:", hash)).Error; err != nil {
				return err
			}
		}
		duplicate, err := libraryDuplicate(tx, tenant, hash, "")
		if err != nil {
			return err
		}
		if duplicate != nil {
			return errReviewRequired
		}
		var existing pendingUpload
		result := tx.Where("tenant_id=? AND file_hash=?", tenant, hash).Limit(1).Find(&existing)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return tx.Create(&row).Error
		}
		if existing.Skipped {
			existing.SourceKey, existing.SourceInfo = row.SourceKey, row.SourceInfo
		}
		if existing.Skipped || existing.Comparison == nil {
			existing.Comparison, existing.Preview, existing.Skipped = row.Comparison, row.Preview, false
			row = existing
			return tx.Model(&row).Select("Comparison", "Preview", "Skipped", "SourceKey", "SourceInfo").Updates(&row).Error
		}
		row = existing
		return nil
	})
	if (err != nil || path != row.ObjectPath) && (!strings.HasPrefix(path, "resource://") || !strings.HasPrefix(http.DetectContentType(body), "image/")) {
		_ = storage.DeleteFile(ctx, path)
	}
	if errors.Is(err, errLibraryRevoked) {
		return nil, 403, err
	}
	if errors.Is(err, errReviewRequired) {
		return nil, 409, errors.New("文件已入库，请刷新后重试")
	}
	if err != nil {
		return nil, 500, errors.New("待核验记录保存失败，请重试")
	}
	return &row, 200, nil
}

func (h *DocumentLibraryHandler) pendingRow(c *gin.Context) *pendingUpload {
	db := h.pendingDB(c)
	if db == nil {
		return nil
	}
	var row pendingUpload
	if db.Where("id=?", c.Param("pending")).First(&row).Error != nil {
		revisionError(c, 404, "待核验文件不存在或已处理，请刷新")
		return nil
	}
	return &row
}

func (h *DocumentLibraryHandler) pendingBody(c *gin.Context) (*pendingUpload, []byte) {
	row := h.pendingRow(c)
	if row == nil {
		return nil, nil
	}
	body, err := h.readStoredObject(c, row.TenantID, row.ObjectPath)
	if err != nil || int64(len(body)) != row.FileSize || libraryHash(body) != row.FileHash {
		revisionError(c, 502, "待核验原件读取或校验失败")
		return nil, nil
	}
	return row, body
}

func (h *DocumentLibraryHandler) DownloadPendingUpload(c *gin.Context) {
	row, body := h.pendingBody(c)
	if row != nil {
		c.Header("Content-Disposition", "attachment; filename*=UTF-8''"+url.PathEscape(row.FileName))
		c.Data(200, "application/octet-stream", body)
	}
}

type pendingComparison struct {
	Data        []documentLibraryCandidate `json:"data"`
	FileHash    string                     `json:"file_hash"`
	ContentHash string                     `json:"content_hash"`
	Status      string                     `json:"status"`
	Truncated   bool                       `json:"truncated"`
}

func sendComparison(c *gin.Context, result *pendingComparison, preview string) {
	c.JSON(200, gin.H{"success": true, "data": result.Data, "file_hash": result.FileHash, "content_hash": result.ContentHash, "status": result.Status, "preview": preview, "truncated": result.Truncated})
}

func (h *DocumentLibraryHandler) refreshPendingComparison(c *gin.Context, row *pendingUpload) error {
	body, err := h.readStoredObject(c, row.TenantID, row.ObjectPath)
	if err != nil || int64(len(body)) != row.FileSize || libraryHash(body) != row.FileHash {
		return errors.New("invalid pending original")
	}
	row.Comparison, row.Preview, err = h.compareLibraryBody(c, row.FileName, body, &libraryWrite{})
	if err != nil {
		return err
	}
	return h.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		if err := recheckLibrary(c, tx, types.OrgRoleEditor); err != nil {
			return err
		}
		r := tx.Model(row).Where("tenant_id=? AND skipped=?", row.TenantID, false).Select("Comparison", "Preview").Updates(row)
		if r.Error != nil {
			return r.Error
		}
		if r.RowsAffected != 1 {
			return errReviewRequired
		}
		return nil
	})
}

// Legacy originals are isolated from version creation, indexing and routing.
func (h *DocumentLibraryHandler) backfillPendingComparisons() {
	var rows []pendingUpload
	if err := h.db.Where("comparison IS NULL AND skipped=?", false).Find(&rows).Error; err != nil {
		log.Print("pending comparison lookup failed")
		return
	}
	for i := range rows {
		row := &rows[i]
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		task := &gin.Context{Request: (&http.Request{}).WithContext(types.WithExecutionTenant(ctx, row.TenantID))}
		task.Set(types.TenantIDContextKey.String(), row.TenantID)
		err := h.refreshPendingComparison(task, row)
		cancel()
		if err != nil {
			log.Printf("pending comparison failed for %s", row.ID)
		}
	}
}

func (h *DocumentLibraryHandler) CheckPendingUpload(c *gin.Context) {
	row := h.pendingRow(c)
	if row == nil {
		return
	}
	refresh := row.Comparison == nil || row.Comparison.Status == "parse_failed" || c.Query("refresh") == "true"
	if !refresh && row.Comparison.Status == "matched" {
		ids := make([]string, 0, len(row.Comparison.Data))
		for _, match := range row.Comparison.Data {
			ids = append(ids, match.DocumentID)
		}
		var docs []types.DocumentLibraryDocument
		if err := h.db.WithContext(c.Request.Context()).Select("id", "current_version").Where("tenant_id=? AND recycled_at IS NULL AND id IN ?", row.TenantID, ids).Find(&docs).Error; err != nil {
			revisionError(c, 500, "候选版本读取失败")
			return
		}
		current := map[string]int{}
		for _, doc := range docs {
			current[doc.ID] = doc.CurrentVersion
		}
		for _, match := range row.Comparison.Data {
			if current[match.DocumentID] != match.Version {
				refresh = true
				break
			}
		}
	}
	if refresh {
		if err := h.refreshPendingComparison(c, row); err != nil {
			if errors.Is(err, errLibraryRevoked) {
				revisionError(c, 403, err.Error())
				return
			}
			revisionError(c, 502, "待核验原件比对失败，请刷新重试")
			return
		}
	}
	sendComparison(c, row.Comparison, row.Preview)
}

func (h *DocumentLibraryHandler) ConfirmPendingUpload(c *gin.Context) {
	row, body := h.pendingBody(c)
	if row == nil {
		return
	}
	action, target, base := c.PostForm("action"), strings.TrimSpace(c.PostForm("document_id")), c.PostForm("base_version")
	if !(action == "new" && target == "" && base == "" || action == "version" && target != "" && base != "") {
		revisionError(c, 400, "请选择保存为新文档或指定已有文档和版本")
		return
	}
	h.saveLibraryVersion(c, row.FileName, body, row)
}

// Skipping is reversible by selecting the same file again.
func (h *DocumentLibraryHandler) SkipPendingUpload(c *gin.Context) {
	db := h.pendingDB(c)
	if db == nil {
		return
	}
	err := h.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		if err := recheckLibrary(c, tx, types.OrgRoleEditor); err != nil {
			return err
		}
		result := tx.Model(&pendingUpload{}).Where("tenant_id=? AND skipped=? AND id=?", documentLibraryTenant(c), false, c.Param("pending")).Update("skipped", true)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return errReviewRequired
		}
		return nil
	})
	if errors.Is(err, errLibraryRevoked) {
		revisionError(c, 403, err.Error())
		return
	}
	if err != nil {
		revisionError(c, 409, "待核验状态已变化，请刷新")
		return
	}
	c.JSON(200, gin.H{"success": true})
}
