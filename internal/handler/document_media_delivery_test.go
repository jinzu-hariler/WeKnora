package handler

import (
	"bufio"
	"encoding/json"
	"github.com/stretchr/testify/require"
	"os"
	"testing"
)

func TestMediaDelivery(t *testing.T) {
	var data map[string]any
	require.NoError(t, json.Unmarshal([]byte(`{"media":[{"media_name":"News","website":"https://ads.news.co.uk"}],"placements":[{"placement_name":"Banner","dimensions":"300x250","supports_link":"yes"}],"prices":[{"placement_name":"Banner","list_price":"$1,500","discount_rate":"10%"},{"placement_name":"Banner","list_price":"2,000"},{"package_name":"Bundle","placement_name":"Banner","list_price":"4000"}]}`), &data))
	out := mediaDelivery(data)
	require.Len(t, out, 3)
	info := out["media_info"].(map[string]any)
	require.Len(t, info, 17)
	require.Equal(t, "news.co.uk", info["domain"])
	require.Nil(t, info["Discount"])
	rows := out["media_placement_info"].([]map[string]any)
	require.Len(t, rows, 3)
	require.Len(t, rows[0], 37)
	require.Equal(t, 1500.0, rows[0]["rate_card"])
	require.Equal(t, 0.1, rows[0]["discount_rate"])
	require.Equal(t, 1, rows[0]["hyperlink"])
	require.Equal(t, "300x250", rows[1]["ad_size"])
	require.Equal(t, "Bundle", rows[2]["placement_name"])
	require.Nil(t, rows[2]["ad_size"])
	require.Nil(t, deliveryNumber("10-30", false))
}

func TestMediaDeliverySamples(t *testing.T) {
	input := os.Getenv("WEKNORA_MEDIA_SAMPLE_DIR")
	if input == "" {
		t.Skip("optional local DocFlow interoperability check")
	}
	in, err := os.Open(input + "/sample.jsonl")
	require.NoError(t, err)
	defer in.Close()
	out, err := os.OpenFile(input+"/converted.jsonl", os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
	require.NoError(t, err)
	defer out.Close()
	var refs []map[string]any
	if raw, err := os.ReadFile(input + "/refs.json"); err == nil {
		require.NoError(t, json.Unmarshal(raw, &refs))
	}
	scanner := bufio.NewScanner(in)
	scanner.Buffer(nil, 32<<20)
	count := 0
	for scanner.Scan() {
		var data map[string]any
		require.NoError(t, json.Unmarshal(scanner.Bytes(), &data))
		require.NoError(t, json.NewEncoder(out).Encode(mediaDeliveries(data, refs)))
		count++
	}
	require.NoError(t, scanner.Err())
	require.Positive(t, count)
}

func TestMediaDeliverySeparatePublishers(t *testing.T) {
	var data map[string]any
	require.NoError(t, json.Unmarshal([]byte(`{"media":[{"media_name":"News"}],"placements":[{"media_name":"Event","placement_name":"Banner"},{"placement_name":"Unknown"}]}`), &data))
	out := mediaDelivery(data)
	require.Equal(t, "News", out["media_info"].(map[string]any)["media"])
	rows := out["media_placement_info"].([]map[string]any)
	require.Len(t, rows, 1)
	require.Equal(t, "Event", rows[0]["media_name"])
}
