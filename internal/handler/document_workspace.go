package handler

import (
	"errors"
	"os"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func libraryEditor(c *gin.Context) bool {
	ctx := c.Request.Context()
	caller := types.CallerFromContext(ctx)
	_, machine := types.TenantAPIKeyScopeFromContext(ctx)
	if g := sharedLibrary(c); g != nil {
		return !machine && !types.IsAutomationRead(ctx) && caller.UserID != "" && caller.Role.HasPermission(types.TenantRoleContributor) && g.Role.HasPermission(types.OrgRoleEditor)
	}
	return !machine && !types.IsAutomationRead(ctx) && caller.UserID != "" && caller.TenantID == documentLibraryTenant(c) && caller.Role.HasPermission(types.TenantRoleContributor)
}

func libraryFolder(raw string) (string, bool) {
	folder := strings.Trim(strings.TrimSpace(raw), "/")
	if folder == "" {
		return "", true
	}
	if utf8.RuneCountInString(folder) > 512 || strings.Contains(folder, "\\") || strings.IndexFunc(folder, unicode.IsControl) >= 0 {
		return "", false
	}
	parts := strings.Split(folder, "/")
	for i, name := range parts {
		name = strings.TrimSpace(name)
		if name == "" || name == "." || name == ".." {
			return "", false
		}
		parts[i] = name
	}
	return strings.Join(parts, "/"), true
}

type libraryChange struct {
	Action       string `json:"action" binding:"required,oneof=move trash restore purge"`
	Folder       string `json:"folder"`
	Confirmation string `json:"confirmation"`
	Items        []struct {
		ID       string `json:"id" binding:"required,max=36"`
		Version  int    `json:"version" binding:"min=1"`
		Revision int    `json:"revision" binding:"min=0"`
	} `json:"items" binding:"required,min=1,max=200,dive"`
}

// Recycling atomically removes managed copies from PublishedLibrary.
func (h *DocumentLibraryHandler) ManageLibrary(c *gin.Context) {
	tenant := documentLibraryTenant(c)
	ctx := c.Request.Context()
	if !libraryEditor(c) {
		revisionError(c, 403, "没有管理权限")
		return
	}
	var req libraryChange
	if c.ShouldBindJSON(&req) != nil {
		revisionError(c, 400, "请检查操作与文档列表")
		return
	}
	c.Set("documentLibrary.action", " "+req.Action)
	targets := make([]libraryTarget, 0, len(req.Items))
	for _, item := range req.Items {
		targets = append(targets, libraryTarget{item.ID, item.Version})
	}
	c.Set("documentLibrary.targets", targets)
	if req.Action == "purge" && (sharedLibrary(c) != nil || !canPurge(ctx, tenant) || req.Confirmation != "DELETE") {
		revisionError(c, 403, "仅管理员确认后可永久删除")
		return
	}
	folder, valid := libraryFolder(req.Folder)
	if !valid {
		revisionError(c, 400, "目录无效")
		return
	}
	ids := make([]string, 0, len(req.Items))
	for _, item := range req.Items {
		ids = append(ids, item.ID)
	}
	db := h.db.WithContext(ctx)
	err := db.Transaction(func(tx *gorm.DB) error {
		if err := recheckLibrary(c, tx, types.OrgRoleEditor); err != nil {
			return err
		}
		var rows []types.DocumentLibraryDocument
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("tenant_id=? AND id IN ?", tenant, ids).Order("id").Find(&rows).Error; err != nil {
			return err
		}
		if len(rows) != len(ids) {
			return gorm.ErrRecordNotFound
		}
		byID := map[string]types.DocumentLibraryDocument{}
		for _, row := range rows {
			byID[row.ID] = row
		}
		fromBin := req.Action == "restore" || req.Action == "purge"
		for _, item := range req.Items {
			row := byID[item.ID]
			if row.Revision != item.Revision || row.CurrentVersion != item.Version || (row.RecycledAt != nil) != fromBin || row.Purging && req.Action != "purge" {
				return gorm.ErrRecordNotFound
			}
		}
		values := map[string]any{"revision": gorm.Expr("revision+1"), "updated_at": time.Now().UTC()}
		switch req.Action {
		case "move":
			values["folder_path"] = folder
		case "trash":
			// Keep finished classifications across recycle/restore. Detach pending work.
			for _, d := range rows {
				if decodeRoute(d.Routing).State == "running" {
					if err := tx.Model(&types.DocumentLibraryDocument{}).Where("tenant_id=? AND id=? AND routing=?", tenant, d.ID, d.Routing).UpdateColumn("routing", "").Error; err != nil {
						return err
					}
				}
			}
			values["recycled_at"] = time.Now().UTC()
			values["recycled_by"] = types.CallerFromContext(ctx).UserID
		case "restore":
			values["recycled_at"] = nil
			values["recycled_by"] = ""
		case "purge":
			values["purging"] = true
		}
		return tx.Model(&types.DocumentLibraryDocument{}).Where("tenant_id=? AND id IN ?", tenant, ids).Updates(values).Error
	})
	if err != nil {
		revisionError(c, 409, "文档已变化，请刷新后重试")
		return
	}
	if req.Action == "purge" {
		for _, id := range ids {
			if err := h.purgeLinkedCopies(c, db, tenant, id); err != nil {
				revisionError(c, 500, "关联副本清理未完成，请重试永久删除")
				return
			}
			if err := h.purgeLibraryObjects(c, db, tenant, id); err != nil {
				revisionError(c, 500, "部分原件清理未完成，请刷新后重试永久删除")
				return
			}
		}
	}
	c.JSON(200, gin.H{"success": true, "data": len(ids)})
}

// Commit the non-restorable flag first. Failed storage cleanup can then
// be retried without exposing a version whose bytes are already gone.
func (h *DocumentLibraryHandler) purgeLibraryObjects(c *gin.Context, db *gorm.DB, tenant uint64, id string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		var doc types.DocumentLibraryDocument
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("tenant_id=? AND id=? AND recycled_at IS NOT NULL AND purging=?", tenant, id, true).First(&doc).Error; err != nil {
			return err
		}
		var versions []types.DocumentLibraryVersion
		if err := tx.Where("tenant_id=? AND document_id=?", tenant, id).Find(&versions).Error; err != nil {
			return err
		}
		paths := map[string]bool{}
		for _, v := range versions {
			paths[v.ObjectPath] = true
			paths[v.SearchTextPath] = true
		}
		delete(paths, "")
		for path := range paths {
			var refs int64
			if err := tx.Model(&types.DocumentLibraryVersion{}).Where("document_id<>? AND (object_path=? OR search_text_path=?)", id, path, path).Count(&refs).Error; err != nil {
				return err
			}
			if refs > 0 {
				continue
			}
			if err := tx.Model(&types.Knowledge{}).Where("file_path=?", path).Count(&refs).Error; err != nil {
				return err
			}
			if refs > 0 {
				continue
			}
			store, err := documentLibraryFileService(c, tenant, path, h.fileService, h.tenantService, h.storageResolver)
			if err != nil {
				return err
			}
			if err = store.DeleteFile(c.Request.Context(), path); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
		for _, model := range []any{&types.DocumentLibraryLink{}, &types.DocumentLibraryTerm{}, &types.DocumentLibraryVersion{}} {
			if err := tx.Where("tenant_id=? AND document_id=?", tenant, id).Delete(model).Error; err != nil {
				return err
			}
		}
		return tx.Delete(&doc).Error
	})
}

func (h *DocumentLibraryHandler) LibraryText(c *gin.Context) {
	tenant := documentLibraryTenant(c)
	var v types.DocumentLibraryVersion
	q := h.db.WithContext(c.Request.Context()).Table("document_library_versions AS v").Select("v.*").
		Where("d.purging=?", false)
	if libraryViewer(c) {
		q = q.Where("(v.effective_at IS NOT NULL OR v.version=d.effective_version) AND v.version<=d.effective_version AND v.parse_status='ready' AND v.approval_status<>'review'")
	}
	err := q.
		Joins("JOIN document_library_documents d ON d.id=v.document_id AND d.tenant_id=v.tenant_id").
		Where("v.tenant_id=? AND v.document_id=? AND v.version=? AND d.recycled_at IS NULL", tenant, c.Param("id"), c.Param("version")).Take(&v).Error
	if err != nil || v.SearchTextPath == "" {
		revisionError(c, 404, "此版本暂无正文")
		return
	}
	body, err := h.readStoredObject(c, tenant, v.SearchTextPath)
	if err != nil {
		revisionError(c, 502, "无法读取版本正文")
		return
	}
	text, truncated := libraryPreview(string(body))
	c.Header("Cache-Control", "no-store")
	c.JSON(200, gin.H{"success": true, "data": text, "truncated": truncated})
}

func libraryPreview(text string) (string, bool) {
	const limit = 200000
	truncated := len(text) > limit
	if truncated {
		text = strings.ToValidUTF8(text[:limit], "")
	}
	return text, truncated
}
