package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// Only durable provenance is exposed with a document. Connector credentials,
// opaque IDs, signed downloads and cursors stay out of the document library.
type librarySourceInfo struct {
	Name       string    `json:"name"`
	Type       string    `json:"type"`
	Path       string    `json:"path"`
	URL        string    `json:"url,omitempty"`
	Version    int       `json:"version"`
	SyncedAt   time.Time `json:"synced_at"`
	ModifiedAt time.Time `json:"modified_at"`
	Removed    bool      `json:"removed,omitempty"`
}

func (info librarySourceInfo) encode() string {
	b, _ := json.Marshal(info)
	return string(b)
}

// Scheduled runs recheck the active member, just like the routing worker.
func (h *DocumentLibraryHandler) LibrarySyncContext(ctx context.Context, ds *types.DataSource) (context.Context, error) {
	var m struct{ Role types.TenantRole }
	if !ds.IsLibrarySource() || ds.TenantID == 0 || h.db.WithContext(ctx).Table("tenant_members m").
		Select("m.role").Joins("JOIN users u ON u.id=m.user_id AND u.is_active=? AND u.deleted_at IS NULL", true).
		Where("m.tenant_id=? AND m.user_id=? AND m.status=? AND m.deleted_at IS NULL", ds.TenantID, ds.LibraryOwnerID, types.TenantMemberStatusActive).
		Take(&m).Error != nil || !m.Role.HasPermission(types.TenantRoleAdmin) {
		return ctx, errors.New("知识源创建人已无本空间管理权限，请由管理员重新配置")
	}
	ctx = types.WithExecutionTenant(ctx, ds.TenantID)
	ctx = types.WithCaller(ctx, types.Caller{UserID: ds.LibraryOwnerID, TenantID: ds.TenantID, Role: m.Role})
	ctx = context.WithValue(ctx, types.UserIDContextKey, ds.LibraryOwnerID)
	return context.WithValue(ctx, types.TenantRoleContextKey, m.Role), nil
}

func (h *DocumentLibraryHandler) SyncLibraryItem(ctx context.Context, ds *types.DataSource, item *types.FetchedItem) (string, error) {
	if !ds.IsLibrarySource() || !librarySourceAdmin(ctx, ds.TenantID) || types.CallerFromContext(ctx).UserID != ds.LibraryOwnerID {
		return "", errors.New("知识源无权写入该文档库")
	}
	if ds.ID == "" || strings.TrimSpace(item.ExternalID) == "" {
		return "", errors.New("知识源未提供稳定的文件标识")
	}
	// Names and paths can change. Only a matching connector instance and
	// external item can append to a previously imported document.
	key := libraryHash([]byte(ds.ID + "\x00" + item.ExternalID))
	db := h.db.WithContext(ctx)
	var doc types.DocumentLibraryDocument
	q := db.Where("tenant_id=? AND source_key=?", ds.TenantID, key).Limit(1).Find(&doc)
	if q.Error != nil {
		return "", errors.New("无法读取知识源关联")
	}
	if doc.RecycledAt != nil || doc.Purging {
		return "skipped", nil
	}
	var previous librarySourceInfo
	if doc.ID != "" && json.Unmarshal([]byte(doc.SourceInfo), &previous) != nil {
		return "", errors.New("文档来源信息异常，请核对原件")
	}
	now := time.Now().UTC()
	if item.IsDeleted {
		if doc.ID == "" || previous.Removed {
			return "skipped", nil
		}
		previous.Removed, previous.SyncedAt = true, now
		return markLibrarySource(db, &doc, previous)
	}
	if len(item.Content) == 0 || len(item.Content) > maxDocumentLibraryUploadSize {
		return "", errors.New("知识源未提供文件正文或文件超过 100 MB")
	}
	folder, name := types.SplitKnowledgeRelativePath(item.FileName)
	if name == "" && strings.HasPrefix(item.ContentType, "text/") {
		name = "document.md"
	}
	folder, valid := libraryFolder(folder)
	if !valid || name == "" || name == "." || name == ".." || strings.IndexFunc(name, unicode.IsControl) >= 0 || utf8.RuneCountInString(name) > 512 || len(filepath.Ext(name)) > 33 {
		return "", errors.New("知识源文件名或目录无效")
	}
	info := librarySourceInfo{Name: ds.Name, Type: ds.Type, Path: item.FileName, URL: types.ValidSourceURL(item.URL), SyncedAt: now, ModifiedAt: item.UpdatedAt}
	if info.URL == "" {
		info.URL = types.ValidSourceURL(item.Metadata["source_url"])
	}
	in := libraryWrite{sourceKey: key, sourceInfo: info.encode(), folder: folder, documentID: doc.ID}
	if doc.ID != "" {
		if !item.UpdatedAt.IsZero() && item.UpdatedAt.Before(previous.ModifiedAt) {
			return "skipped", nil
		}
		in.baseVersion = strconv.Itoa(doc.CurrentVersion)
	} else if title := strings.TrimSpace(item.Title); title != "" && utf8.RuneCountInString(title) <= 512 && strings.IndexFunc(title, unicode.IsControl) < 0 {
		in.title = title
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "/document-library", nil)
	if err != nil {
		return "", err
	}
	c := &gin.Context{Request: req}
	c.Set(types.UserIDContextKey.String(), ds.LibraryOwnerID)
	c.Set(types.TenantIDContextKey.String(), ds.TenantID)

	hash := libraryHash(item.Content)
	dup, err := libraryDuplicate(db, ds.TenantID, hash, "")
	if err != nil {
		return "", errors.New("无法核对文档版本")
	}
	if dup != nil {
		if dup.DocumentID == doc.ID && dup.MatchedVersion == doc.CurrentVersion {
			info.Version = doc.CurrentVersion
			return markLibrarySource(db, &doc, info)
		}
		// An exact match to a manual upload or a historical version must
		// not transfer ownership or silently roll back an effective version.
		return "skipped", nil
	}
	if doc.ID != "" && ds.ConflictStrategy == types.ConflictStrategySkip {
		return "skipped", nil
	}
	var held pendingUpload
	if db.Where("tenant_id=? AND file_hash=?", ds.TenantID, hash).Limit(1).Find(&held).Error != nil {
		return "", errors.New("无法读取待核验清单")
	}
	if held.ID != "" && (!held.Skipped || held.SourceKey == key) {
		return "skipped", nil
	}
	// Never silently overwrite an intervening manual revision. New ambiguous
	// documents go to the same review inbox as a browser upload.
	review := doc.ID != "" && previous.Version != doc.CurrentVersion
	if doc.ID == "" {
		comparison, _, err := h.compareLibraryBody(c, name, item.Content, &in)
		if err != nil {
			return "", errors.New("无法比对知识源原件")
		}
		for _, match := range comparison.Data {
			if match.Kind == "content" || (match.Kind == "version" && match.MatchPercent >= 80) {
				review = true
				break
			}
		}
	}
	if !review {
		result, _, err := h.writeLibraryVersion(c, name, item.Content, nil, in)
		if err != nil {
			return "", err
		}
		if result.Duplicate == nil {
			if doc.ID == "" {
				return "created", nil
			}
			return "updated", nil
		}
		if result.Duplicate.Kind == "file" {
			return "skipped", nil
		}
	}
	_, _, err = h.stageLibraryBody(c, name, item.Content, in)
	return "review", err
}

func markLibrarySource(db *gorm.DB, doc *types.DocumentLibraryDocument, info librarySourceInfo) (string, error) {
	q := db.Model(doc).Where("tenant_id=? AND current_version=? AND recycled_at IS NULL AND source_info=?", doc.TenantID, doc.CurrentVersion, doc.SourceInfo).
		UpdateColumn("source_info", info.encode())
	if q.Error != nil || q.RowsAffected != 1 {
		return "", errors.New("文档已变化，请重新同步")
	}
	return "skipped", nil
}
