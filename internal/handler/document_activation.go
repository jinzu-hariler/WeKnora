package handler

import (
	"strconv"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// Advance both pointers in the same transaction as the immutable version.
// A failed extraction stays downloadable without displacing the last usable copy.
func advanceLibraryVersion(tx *gorm.DB, doc *types.DocumentLibraryDocument, v *types.DocumentLibraryVersion, title string) error {
	updates := map[string]any{"routing": "", "title": title, "current_version": v.Version, "updated_at": time.Now().UTC()}
	if v.EffectiveAt != nil {
		updates["effective_version"] = v.Version
	}
	result := tx.Model(doc).Where("tenant_id=? AND recycled_at IS NULL AND current_version=?", doc.TenantID, v.Version-1).Updates(updates)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// Retrying distribution cannot select or promote another revision.
func (h *DocumentLibraryHandler) RetryLibrarySync(c *gin.Context) {
	tenant := documentLibraryTenant(c)
	caller := types.CallerFromContext(c.Request.Context())
	if !libraryEditor(c) || !caller.Role.HasPermission(types.TenantRoleAdmin) {
		revisionError(c, 403, "仅所有者和管理员可重试同步")
		return
	}
	n, err := strconv.Atoi(c.Param("version"))
	if err != nil || n <= 0 {
		revisionError(c, 400, "版本无效")
		return
	}
	var version types.DocumentLibraryVersion
	result := libraryVersions(h.db.WithContext(c.Request.Context()), tenant).Select("v.*").
		Where("v.document_id=? AND v.version=? AND v.version=d.effective_version AND v.parse_status='ready'", c.Param("id"), n).Take(&version)
	if result.Error != nil {
		revisionError(c, 404, "生效版本不存在，请刷新后重试")
		return
	}
	body, err := h.readStoredObject(c, tenant, version.ObjectPath)
	if err != nil || len(body) == 0 || (version.FileHash != "" && libraryHash(body) != version.FileHash) {
		revisionError(c, 502, "无法校验原件，未执行同步")
		return
	}
	failed := h.syncLinkedKnowledgeBases(c, version.DocumentID, n, body, version.FileName)
	c.JSON(200, gin.H{"success": true, "data": gin.H{"sync_failed": failed}})
}
