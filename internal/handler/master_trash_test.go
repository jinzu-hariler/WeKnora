package handler

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
)

func TestMasterBinAdminScope(t *testing.T) {
	for _, role := range []types.TenantRole{types.TenantRoleOwner, types.TenantRoleAdmin, types.TenantRoleContributor, types.TenantRoleViewer} {
		ctx := types.WithCaller(context.Background(), types.Caller{UserID: "tester", TenantID: 7, Role: role})
		want := role == types.TenantRoleOwner || role == types.TenantRoleAdmin
		if canPurge(ctx, 7) != want || canPurge(ctx, 8) || canPurge(types.WithAutomationRead(ctx), 7) {
			t.Fatal(role)
		}
	}
}
