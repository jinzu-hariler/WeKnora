package handler

import (
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Business fields belong to the document family. A rollback changes content,
// not the current owner, region or other user-maintained fields.
func (h *DocumentLibraryHandler) UpdateBusinessMetadata(c *gin.Context) {
	var req struct {
		Revision *int              `json:"revision"`
		Fields   map[string]string `json:"fields"`
	}
	if !libraryEditor(c) {
		revisionError(c, 403, "没有编辑权限")
		return
	}
	if c.ShouldBindJSON(&req) != nil || req.Revision == nil || req.Fields == nil || len(req.Fields) > 20 {
		revisionError(c, 400, "最多填写 20 项业务元数据")
		return
	}
	fields := map[string]string{}
	for key, value := range req.Fields {
		k, v := strings.TrimSpace(key), strings.TrimSpace(value)
		_, dup := fields[k]
		if k == "" || v == "" || dup || len(k) > 64 || len(v) > 1000 || strings.ContainsAny(k, "\x00\r\n") || strings.ContainsRune(v, 0) || strings.HasPrefix(strings.ToLower(k), "document_library_") || k == "__proto__" || k == "constructor" || k == "prototype" {
			revisionError(c, 400, "字段重复、保留、为空或过长")
			return
		}
		fields[k] = v
	}
	raw, _ := json.Marshal(fields)
	tenant, id := documentLibraryTenant(c), c.Param("id")
	db := h.db.WithContext(c.Request.Context())
	var links []types.DocumentLibraryLink
	if db.Where("tenant_id=? AND document_id=?", tenant, id).Find(&links).Error != nil {
		revisionError(c, 500, "关联读取失败")
		return
	}
	allowed := map[string]bool{}
	for _, l := range links {
		if _, err := h.linkWriteContext(c, l.KnowledgeBaseID); err != nil {
			revisionError(c, 403, "无权编辑关联知识库")
			return
		}
		allowed[l.ID] = true
	}
	err := db.Transaction(func(tx *gorm.DB) error {
		var doc types.DocumentLibraryDocument
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id=? AND tenant_id=? AND revision=? AND recycled_at IS NULL", id, tenant, *req.Revision).Take(&doc).Error; err != nil {
			return err
		}
		if err := tx.Where("tenant_id=? AND document_id=?", tenant, id).Find(&links).Error; err != nil {
			return err
		}
		for _, link := range links {
			if !allowed[link.ID] {
				return gorm.ErrRecordNotFound
			}
			if err := writeBusinessFields(tx, link, doc.BusinessMetadata, string(raw)); err != nil {
				return err
			}
		}
		r := tx.Model(&doc).Where("revision=?", *req.Revision).Updates(map[string]any{"business_metadata": string(raw), "revision": gorm.Expr("revision+1"), "updated_at": time.Now().UTC()})
		if r.RowsAffected != 1 {
			return gorm.ErrRecordNotFound
		}
		return r.Error
	})
	if err != nil {
		revisionError(c, 409, "文档或关联字段已变化，请刷新并核对同名字段")
		return
	}
	c.JSON(200, gin.H{"success": true, "data": fields})
}

// Preserve unrelated KB fields and refuse to overwrite independent edits.
func writeBusinessFields(tx *gorm.DB, l types.DocumentLibraryLink, old, next string) error {
	var k types.Knowledge
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id,metadata,custom_metadata").Where("id=? AND tenant_id=? AND knowledge_base_id=?", l.KnowledgeID, l.TenantID, l.KnowledgeBaseID).Take(&k).Error; err != nil {
		return err
	}
	if k.GetMetadata()["document_library_id"] != l.DocumentID {
		return gorm.ErrRecordNotFound
	}
	values := map[string]any{}
	prev, fields := map[string]string{}, map[string]string{}
	if old == "" {
		old = "{}"
	}
	if json.Unmarshal([]byte(old), &prev) != nil || json.Unmarshal([]byte(next), &fields) != nil || len(k.CustomMetadata) > 0 && json.Unmarshal(k.CustomMetadata, &values) != nil || values == nil {
		return errors.New("invalid metadata")
	}
	for key, v := range prev {
		if val, ok := values[key]; ok && val != v {
			return errors.New("metadata changed")
		}
		delete(values, key)
	}
	for key, v := range fields {
		if _, ok := values[key]; ok {
			return errors.New("field already exists")
		}
		values[key] = v
	}
	if len(values) > 20 {
		return errors.New("too many fields")
	}
	raw, err := json.Marshal(values)
	if err != nil {
		return err
	}
	return tx.Model(&k).Where("tenant_id=?", l.TenantID).Update("custom_metadata", types.JSON(raw)).Error
}

// Independently uploaded or legacy duplicate files are never ours to delete.
func (h *DocumentLibraryHandler) purgeLinkedCopies(c *gin.Context, db *gorm.DB, tenant uint64, id string) error {
	var links []types.DocumentLibraryLink
	if err := db.Where("tenant_id=? AND document_id=?", tenant, id).Find(&links).Error; err != nil {
		return err
	}
	for _, l := range links {
		var k types.Knowledge
		err := db.Select("id,metadata").Where("tenant_id=? AND knowledge_base_id=? AND id=?", tenant, l.KnowledgeBaseID, l.KnowledgeID).Take(&k).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		if k.GetMetadata()["document_library_id"] != id {
			continue
		}
		ctx, err := h.linkWriteContext(c, l.KnowledgeBaseID)
		if err != nil {
			return err
		}
		if err = h.knowledgeService.DeleteKnowledge(ctx, k.ID); err != nil {
			return err
		}
	}
	return nil
}
