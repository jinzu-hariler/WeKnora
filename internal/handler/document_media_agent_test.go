package handler

import (
	"context"
	"encoding/json"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"

	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"os"
	"testing"
)

type fakeMediaChat = chat.Chat
type publisherMock struct{ fakeMediaChat }

func (publisherMock) Chat(ctx context.Context, msgs []chat.Message, opts *chat.ChatOptions) (*types.ChatResponse, error) {
	return &types.ChatResponse{Content: `{"names":["New York Post","unrelated","NYT","NYT","private","client proposal"]}`}, nil
}
func TestMediaIdentity(t *testing.T) {
	h := DocumentLibraryHandler{}
	rows := newMediaRows()
	rows["prices"] = []map[string]any{{"media_name": "New York Post", "price": "$1000"}}
	rows["placements"] = []map[string]any{{"media_name": "NYT"}, {"media_name": "private"}}
	names, ok := h.identifyPublishers(mediaContext(context.Background(), 1), mediaSource{}, publisherMock{}, rows)
	require.True(t, ok)
	require.Equal(t, []string{"New York Post", "NYT"}, names)
}
func TestMediaWebAnswer(t *testing.T) {
	var out webAnswer
	require.NoError(t, json.Unmarshal([]byte(`{"facts":[{"source":"[1]","fields":{"categories":["News","Media"],"other":{}}},{"source":{}},{"source":2,"placement_name":"Banner","fields":{"dimensions":"300x250"}}]}`), &out))
	require.Len(t, out.Facts, 2)
	require.Equal(t, "News, Media", out.Facts[0].Fields["categories"])
	require.Equal(t, "Banner", out.Facts[1].Placement)
	require.Error(t, json.Unmarshal([]byte(`{"not_facts":true}`), &out))
}
func TestMediaWeb(t *testing.T) {
	require.True(t, safeMediaName("Example Media"))
	for _, bad := range []string{"test@example.org", "USD $550", "Client Proposal", "内部报价", "https://example.org", "filename.pdf"} {
		require.False(t, safeMediaName(bad))
	}
	sources := publicMediaSources("Example Media", []*types.WebSearchResult{{Title: "Example Media", URL: "javascript:bad"}, {Title: "unrelated", URL: "https://unrelated.example"}, {Title: "Example Media", URL: "https://news.example/kit", Snippet: "UK newspaper Banner 300x250"}})
	require.Len(t, sources, 1)
	rows := newMediaRows()
	rows["media"] = append(rows["media"], map[string]any{"media_name": "Example Media", "country": "US"})
	rows["prices"] = append(rows["prices"], map[string]any{"price": "internal $500"})
	facts := []webFact{{1, "", map[string]string{"country": "UK", "media_type": "newspaper", "operator": "unknown", "price": "UK"}}, {1, "Banner", map[string]string{"dimensions": "300x250"}}, {2, "Banner", nil}, {1, "Fake", nil}}
	require.Zero(t, applyWebFacts(rows, sources, facts))
	for i := range facts {
		if facts[i].Fields != nil {
			facts[i].Fields["evidence"] = "Example Media UK newspaper Banner 300x250"
		}
	}
	require.Zero(t, applyWebFacts(rows, sources, facts))
	sources[0].Body = "The official inventory of Example Media UK newspaper Banner 300x250"
	require.Positive(t, applyWebFacts(rows, sources, facts))
	require.Zero(t, applyWebFacts(rows, sources, facts))
	require.Len(t, rows["placements"], 1)
	require.Equal(t, "300x250", rows["placements"][0]["dimensions"])
	require.Equal(t, "US", rows["media"][0]["country"])
	require.Equal(t, "newspaper", rows["media"][0]["media_type"])
	require.Contains(t, rows["media"][0], "web_evidence")
	require.NotContains(t, rows["media"][0], "operator")
	require.NotContains(t, rows["media"][0], "price")
	require.Equal(t, "internal $500", rows["prices"][0]["price"])
	rows["placements"] = []map[string]any{{"media_name": "Example Media", "placement_name": "Banner", "region": "US"}, {"media_name": "Example Media", "placement_name": "Banner", "region": "UK"}}
	require.Zero(t, applyWebFacts(rows, sources, facts[1:2]))
	require.NotContains(t, rows["placements"][0], "dimensions")
}
func TestMediaAgentDefaults(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"))
	require.NoError(t, err)
	b, err := os.ReadFile("../../migrations/sqlite/000068_media_agent.up.sql")
	require.NoError(t, err)
	require.NoError(t, db.Exec(string(b)).Error)
	h := DocumentLibraryHandler{db: db}
	a, err := h.mediaConfig(3)
	require.NoError(t, err)
	require.True(t, a.Enabled)
	require.Empty(t, a.ProviderID)
	a.TenantID = 3
	a.Enabled = false
	require.NoError(t, db.Clauses(clause.OnConflict{UpdateAll: true}).Create(&a).Error)
	a, err = h.mediaConfig(3)
	require.NoError(t, err)
	require.False(t, a.Enabled)
	other, err := h.mediaConfig(4)
	require.NoError(t, err)
	require.True(t, other.Enabled)
	require.NoError(t, db.Create(&mediaRun{ID: "1", TenantID: 3}).Error)
}

func TestMediaRequiresPublisherBody(t *testing.T) {
	src := webSource{Name: "YallaMotor", URL: "https://example.org/kit", Title: "YallaMotor Media Kit"}
	require.Empty(t, verifiedMediaBody(src, ""))
	require.Empty(t, verifiedMediaBody(src, "Advertising specifications for other unrelated brands. Homepage banner and app sponsorship offers."))
	body := "YallaMotor Media Kit. Homepage banner and app sponsorship formats available for booking."
	require.Equal(t, body, verifiedMediaBody(src, body))
}
