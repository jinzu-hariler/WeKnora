package handler

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"testing"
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
	m := start(1, "media")
	f := start(1, "fact")
	other := start(2, "media")
	require.NoError(t, setBusiness(db, 1, []string{"media"}, "paused"))
	require.NoError(t, m.Err())
	_, _, ok := beginBusiness(context.Background(), db.Session(&gorm.Session{NewDB: true}), 1, "media")
	require.False(t, ok)
	require.NoError(t, setBusiness(db, 1, businessNames, "stopped"))
	require.ErrorIs(t, m.Err(), context.Canceled)
	require.ErrorIs(t, f.Err(), context.Canceled)
	require.NoError(t, other.Err())
	require.NoError(t, setBusiness(db, 1, []string{"media"}, "running"))
	start(1, "media")
	_, _, ok = beginBusiness(context.Background(), db, 1, "routing")
	require.False(t, ok)
}
func TestMediaPublisherZip(t *testing.T) {
	var data map[string]any
	require.NoError(t, json.Unmarshal([]byte(`{"media":[{"media_name":"The A"},{"media_name":"B"}],"placements":[{"media_name":"The A","placement_name":"banner"},{"media_name":"B","placement_name":"banner"}],"prices":[{"media_name":"B","placement_name":"banner","list_price":"40"}]}`), &data))
	d := mediaDeliveries(data, []map[string]any{{"id": "1234", "media": "A"}})
	require.Len(t, d, 2)
	for _, v := range d {
		rows := v["media_placement_info"].([]map[string]any)
		require.Len(t, rows, 1)
		require.Len(t, rows[0], 37)
		require.Equal(t, v["media_info"].(map[string]any)["media"], rows[0]["media_name"])
		if rows[0]["media_name"] == "A" {
			require.Equal(t, "1234", rows[0]["media_id"])
			require.Nil(t, rows[0]["rate_card"])
		} else {
			require.Equal(t, 40.0, rows[0]["rate_card"])
		}
	}
	var buf bytes.Buffer
	source := mediaSource{Deliveries: d, Manifest: []byte("{}")}
	source.FileName = "sample.pdf"
	require.NoError(t, writeMediaZip(zip.NewWriter(&buf), source, []byte("test")))
	z, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	require.NoError(t, err)
	require.Len(t, z.File, 4)
	for _, path := range []string{"original/sample.pdf", "media/001.json", "media/002.json", "manifest.json"} {
		_, err = z.Open(path)
		require.NoError(t, err)
	}
}
