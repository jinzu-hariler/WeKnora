package handler

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestBusinessLifecycle(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&businessAgentControl{}))
	start := func(id uint64, key string) context.Context {
		ctx, finish, ok := beginBusiness(context.Background(), db, id, key)
		require.True(t, ok)
		t.Cleanup(finish)
		return ctx
	}
	route := start(1, "routing")
	f := start(1, "fact")
	other := start(2, "routing")
	require.NoError(t, setBusiness(db, 1, []string{"routing"}, "paused"))
	require.NoError(t, route.Err())
	_, _, ok := beginBusiness(context.Background(), db.Session(&gorm.Session{NewDB: true}), 1, "routing")
	require.False(t, ok)
	require.NoError(t, setBusiness(db, 1, businessNames, "stopped"))
	require.ErrorIs(t, route.Err(), context.Canceled)
	require.ErrorIs(t, f.Err(), context.Canceled)
	require.NoError(t, other.Err())
	require.NoError(t, setBusiness(db, 1, []string{"routing"}, "running"))
	start(1, "routing")
	_, _, ok = beginBusiness(context.Background(), db, 1, "fact")
	require.False(t, ok)
}
func TestBusinessRetiredAgent(t *testing.T) {
	require.ElementsMatch(t, []string{"routing", "fact"}, businessNames)
	_, _, admitted := beginBusiness(context.Background(), nil, 7, "media")
	require.False(t, admitted)
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&businessAgentControl{}))
	require.NoError(t, db.Create(&businessAgentControl{TenantID: 7, Agent: "media", State: "stopped"}).Error)
	r := documentHandlerRouter()
	r.PUT("/business-agents", (&DocumentLibraryHandler{db: db}).BusinessAgents)
	for _, state := range []string{"running", "release_held"} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest("PUT", "/business-agents", strings.NewReader(`{"agent":"media","state":"`+state+`"}`)))
		require.Equal(t, 400, w.Code)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("PUT", "/business-agents", strings.NewReader(`{"agent":"all","state":"running"}`)))
	require.Equal(t, 200, w.Code)
	var retired businessAgentControl
	require.NoError(t, db.Where("tenant_id=? AND agent=?", 7, "media").Take(&retired).Error)
	require.Equal(t, "stopped", retired.State)
}
