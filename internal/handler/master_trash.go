package handler

import (
	"context"
	"errors"

	mv "github.com/Tencent/WeKnora/internal/masterversion"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func (h *DocumentLibraryHandler) MasterBinList(c *gin.Context) {
	kb := revisionKB(c)
	if kb == nil {
		return
	}
	var input struct {
		IDs []string `json:"ids" binding:"max=200,dive,required,max=36"`
	}
	if c.ShouldBindJSON(&input) != nil {
		revisionError(c, 400, "请检查文件列表")
		return
	}
	rows, err := mv.BinEntries(h.db.WithContext(c.Request.Context()), kb.TenantID, kb.ID, input.IDs)
	if errors.Is(err, mv.ErrConflict) {
		revisionError(c, 409, "请先将所选文件纳入版本管理，再移入回收站")
		return
	}
	if err != nil {
		revisionError(c, 500, "无法读取回收站")
		return
	}
	if len(input.IDs) == 0 && len(rows) > 0 {
		actors := map[string]string{}
		var ids []string
		for _, r := range rows {
			ids = append(ids, r.DeletedBy)
		}
		var users []types.User
		if err := h.db.WithContext(c.Request.Context()).Select("id, username").Where("id IN ?", ids).Find(&users).Error; err != nil {
			revisionError(c, 500, "读取删除人失败")
			return
		}
		for _, u := range users {
			actors[u.ID] = u.Username
		}
		for i := range rows {
			rows[i].DeletedBy = actors[rows[i].DeletedBy]
		}
	}
	c.JSON(200, gin.H{"success": true, "data": rows, "can_purge": canPurge(c.Request.Context(), kb.TenantID)})
}

func (h *DocumentLibraryHandler) MasterBinChange(c *gin.Context) {
	kb := revisionKB(c)
	if kb == nil {
		return
	}
	actor := c.GetString(types.UserIDContextKey.String())
	if actor == "" {
		revisionError(c, 403, "请以用户身份操作")
		return
	}
	var input struct {
		Action string        `json:"action" binding:"required,oneof=trash restore"`
		Items  []mv.BinEntry `json:"items" binding:"required,min=1,max=200,dive"`
	}
	if c.ShouldBindJSON(&input) != nil {
		revisionError(c, 400, "请检查文件列表")
		return
	}
	err := mv.ChangeBin(h.db.WithContext(c.Request.Context()), kb.TenantID, kb.ID, actor, input.Items, input.Action == "restore")
	switch {
	case errors.Is(err, mv.ErrScheduled):
		revisionError(c, 409, mv.ErrScheduled.Error())
	case errors.Is(err, mv.ErrConflict) || errors.Is(err, gorm.ErrRecordNotFound):
		revisionError(c, 409, "文件状态已变化，请刷新后重试")
	case err != nil:
		revisionError(c, 500, "操作失败，请刷新后重试")
	default:
		c.JSON(200, gin.H{"success": true, "data": len(input.Items)})
	}
}

func canPurge(ctx context.Context, tenant uint64) bool {
	caller := types.CallerFromContext(ctx)
	_, machine := types.TenantAPIKeyScopeFromContext(ctx)
	return !machine && !types.IsAutomationRead(ctx) && caller.TenantID == tenant && caller.UserID != "" && caller.Role.HasPermission(types.TenantRoleAdmin)
}

func (h *DocumentLibraryHandler) MasterBinPurge(c *gin.Context) {
	kb := revisionKB(c)
	if kb == nil {
		return
	}
	ctx := c.Request.Context()
	if !canPurge(ctx, kb.TenantID) {
		revisionError(c, 403, "仅本空间管理员可永久删除")
		return
	}
	var input struct {
		Items        []mv.BinEntry `json:"items" binding:"required,min=1,max=200,dive"`
		Confirmation string        `json:"confirmation" binding:"required,eq=DELETE"`
	}
	if c.ShouldBindJSON(&input) != nil {
		revisionError(c, 400, "请确认永久删除")
		return
	}
	err := mv.Purge(ctx, h.db.WithContext(ctx), kb.TenantID, kb.ID, types.CallerFromContext(ctx).UserID, input.Items, h.knowledgeService.DeleteKnowledgeList)
	if errors.Is(err, mv.ErrConflict) || errors.Is(err, gorm.ErrRecordNotFound) {
		revisionError(c, 409, "记录已变更或正在清理，请刷新后检查")
		return
	}
	if err != nil {
		revisionError(c, 500, "清理未完成，请刷新检查状态")
		return
	}
	c.JSON(200, gin.H{"success": true, "data": len(input.Items)})
}
