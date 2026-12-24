package handler

import (
	"encoding/json"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// DocFlow's persisted PLACEMENT_FIELDS differ from the prompt example.
// Keep provenance and internal extraction state out of the delivery contract.
const deliveryMediaKeys = "media|Group|media type|publisher_type|interest|Brand match|region|Demographics|Currency|Discount|description|shelf_status|website|domain|featured_industry|featured_brands|remark"
const deliveryPlacementKeys = "标题|media_id|media_name|region|platform_website|placement_name|placement_id|page_position|Media Resources Type|hyperlink|placement_type|placement_format|page_type|page_url_example|demo|booking_type|exclusivity|third_party_tracking|kpi_type（可多选）|kpi_metrics|kpi_value|pricing_model|rate_card|min_spend|Ad Duration|inventory_note|editorial_restriction|mini_quantity|max_quantity|remark|marketing_purpose|ad_size|unit_price(net_price)|discount_rate|currency|shelf_status|tax_rate"

func emptyDelivery(keys string) map[string]any {
	out := map[string]any{}
	for _, key := range strings.Split(keys, "|") {
		out[key] = nil
	}
	return out
}

func deliveryString(row map[string]any, key string) string {
	v, _ := row[key].(string)
	v = strings.TrimSpace(v)
	switch strings.ToLower(v) {
	case "unknown", "null", "none", "n/a", "待核实", "原文未说明":
		return ""
	}
	return v
}

func deliveryMap(dst, src map[string]any, mapping map[string]string) {
	for key, field := range mapping {
		if v := deliveryString(src, key); v != "" && dst[field] == nil {
			dst[field] = v
		}
	}
}

var deliveryAmount = regexp.MustCompile(`^(?:[$€£¥]\s*)?([+-]?(?:[0-9]{1,3}(?:,[0-9]{3})+|[0-9]+)(?:\.[0-9]+)?)(%?)$`)

func deliveryNumber(raw string, rate bool) any {
	m := deliveryAmount.FindStringSubmatch(raw)
	if m == nil || (!rate && m[2] != "") {
		return nil
	}
	n, err := strconv.ParseFloat(strings.ReplaceAll(m[1], ",", ""), 64)
	if err != nil || n >= 1e15 || n <= -1e15 {
		return nil
	}
	if m[2] == "%" {
		n /= 100
	}
	return n
}

func deliveryDomain(website string) string {
	if !strings.Contains(website, "://") {
		website = "https://" + website
	}
	u, err := url.Parse(website)
	if err != nil || u.User != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return ""
	}
	parts := strings.Split(strings.ToLower(strings.Trim(u.Hostname(), ".")), ".")
	n := len(parts)
	if n < 2 {
		return ""
	}
	suffix := strings.Join(parts[n-2:], ".")
	if n > 2 && strings.Contains(" co.uk org.uk ac.uk com.au net.au org.au co.nz com.br com.cn com.sg co.jp co.in ", " "+suffix+" ") {
		return parts[n-3] + "." + suffix
	}
	return suffix
}

func deliveryPrice(row, price map[string]any) {
	deliveryMap(row, price, map[string]string{"applicable_region": "region", "pricing_model": "pricing_model", "minimum_quantity": "mini_quantity", "maximum_quantity": "max_quantity", "currency": "currency"})
	for k, dst := range map[string]string{"list_price": "rate_card", "negotiated_price": "unit_price(net_price)", "minimum_spend": "min_spend", "discount_rate": "discount_rate", "tax_rate": "tax_rate"} {
		row[dst] = deliveryNumber(deliveryString(price, k), strings.HasSuffix(k, "_rate"))
	}
	// An unqualified price isn't necessarily a net price or a rate card.
	for _, key := range []string{"price", "list_price", "negotiated_price", "pricing_unit", "price_type", "valid_from", "valid_to", "campaign_duration", "applicable_customer", "conditions", "additional_fees", "tax_included"} {
		if value := deliveryString(price, key); value != "" {
			appendDeliveryNote(row, key+"="+value)
		}
	}
}

func appendDeliveryNote(row map[string]any, note string) {
	if prev := deliveryString(row, "remark"); prev != "" {
		note = prev + "; " + note
	}
	row["remark"] = note
}

func deliveryIdentity(name string) string {
	return strings.ToLower(strings.Join(strings.Fields(name), " "))
}

func mediaDelivery(data map[string]any) map[string]any {
	info := emptyDelivery(deliveryMediaKeys)
	groups := map[string][]map[string]any{}
	names := map[string]string{}
	date := map[string]any{"value": nil, "source": "unavailable", "evidence": nil}
	for _, kind := range []string{"media", "placements", "packages", "prices"} {
		items, _ := data[kind].([]any)
		for _, item := range items {
			r, ok := item.(map[string]any)
			if !ok {
				continue
			}
			groups[kind] = append(groups[kind], r)
			if name := deliveryString(r, "media_name"); name != "" {
				names[deliveryIdentity(name)] = name
			}
		}
	}
	// Only inherit a publisher if the document identifies exactly one.
	single := ""
	if len(names) == 1 {
		for _, name := range names {
			single = name
		}
	}
	// Offers may name an event or sub-brand, not the document's publisher.
	// Use the source publisher records first. The filename can disambiguate
	// existing names but may never introduce one.
	primary := single
	publishers := map[string]string{}
	for _, r := range groups["media"] {
		if name := deliveryString(r, "media_name"); name != "" && r["source"] != "web_search" {
			publishers[deliveryIdentity(name)] = name
		}
	}
	if len(publishers) == 1 {
		for _, name := range publishers {
			primary = name
		}
	}
	if len(publishers) > 1 {
		src, _ := data["source"].(map[string]any)
		title := mediaKey(deliveryString(src, "file_name"))
		for _, name := range publishers {
			token := mediaKey(name)
			if len([]rune(token)) >= 4 && strings.Contains(title, token) {
				if primary != "" {
					primary = ""
					break
				}
				primary = name
			}
		}
	}
	if primary != "" {
		info["media"] = primary
	}
	for _, r := range groups["media"] {
		if v := deliveryString(r, "publication_date"); v != "" {
			evidence, _ := r["evidence"].(map[string]any)
			if quote := deliveryString(evidence, "text"); strings.Contains(quote, v) {
				date = map[string]any{"value": v, "source": "uploaded_file", "evidence": quote}
			}
		}
		if primary == "" || deliveryIdentity(deliveryString(r, "media_name")) != deliveryIdentity(primary) {
			continue
		}
		deliveryMap(info, r, map[string]string{"parent_group": "Group", "media_type": "media type", "publisher_type": "publisher_type", "interest": "interest", "brand_match": "Brand match", "coverage_regions": "region", "demographics": "Demographics", "currency": "Currency", "description": "description", "featured_industry": "featured_industry", "remark": "remark"})
		if site := deliveryString(r, "website"); site != "" && info["website"] == nil {
			if domain := deliveryDomain(site); domain != "" {
				info["website"] = site
				info["domain"] = domain
			}
		}
	}
	rows := []map[string]any{}
	type identity struct{ kind, publisher, name string }
	index := map[identity][]int{}
	priced := map[int]bool{}
	for _, kind := range []string{"placements", "packages", "prices"} {
		for _, r := range groups[kind] {
			publisher := deliveryString(r, "media_name")
			if publisher == "" {
				publisher = single
			}
			if publisher == "" {
				continue
			}
			name := deliveryString(r, "placement_name")
			group := "placements"
			if pkg := deliveryString(r, "package_name"); pkg != "" {
				name = pkg
				group = "packages"
			}
			if name == "" {
				continue
			}
			key := identity{group, deliveryIdentity(publisher), deliveryIdentity(name)}
			row := emptyDelivery(deliveryPlacementKeys)
			if deliveryIdentity(primary) == deliveryIdentity(publisher) {
				publisher = primary
			}
			row["media_id"] = "MED-" + strings.ToUpper(libraryHash([]byte(strings.ToLower(publisher)))[:16])
			row["media_name"] = publisher
			row["placement_name"] = name
			if group == "packages" {
				row["Media Resources Type"] = "package"
			}
			if kind == "prices" {
				// Never attach an offer to an arbitrary regional variant or package component.
				if ids := index[key]; len(ids) == 1 {
					base := rows[ids[0]]
					region := deliveryString(r, "applicable_region")
					if region == "" || base["region"] == nil || base["region"] == region {
						for k, v := range base {
							row[k] = v
						}
						priced[ids[0]] = true
					}
				}
				deliveryPrice(row, r)
			} else {
				deliveryMap(row, r, map[string]string{"placement_code": "placement_id", "region": "region", "position": "page_position", "resource_type": "Media Resources Type", "ad_format": "placement_type", "creative_format": "placement_format", "dimensions": "ad_size", "example_url": "page_url_example", "booking_method": "booking_type", "third_party_tracking": "third_party_tracking", "inventory": "inventory_note", "content_restrictions": "editorial_restriction", "ad_duration": "Ad Duration", "platform_website": "platform_website", "page_type": "page_type", "marketing_purpose": "marketing_purpose", "kpi_type": "kpi_type（可多选）", "kpi_metrics": "kpi_metrics", "kpi_value": "kpi_value", "remark": "remark", "demo": "demo"})
				for key, dst := range map[string]string{"supports_link": "hyperlink", "exclusivity": "exclusivity"} {
					switch strings.ToLower(deliveryString(r, key)) {
					case "yes", "true", "1", "是":
						row[dst] = 1
					case "no", "false", "0", "否":
						row[dst] = 0
					}
				}
				for _, field := range []string{"device", "display_duration", "file_size_limit", "production_lead_time", "material_deadline", "deliverables", "description", "placements", "quantities", "bonus_resources", "restrictions", "validity"} {
					if val := deliveryString(r, field); val != "" {
						appendDeliveryNote(row, field+"="+val)
					}
				}
				index[key] = append(index[key], len(rows))
			}
			rows = append(rows, row)
		}
	}
	result := rows[:0]
	for i, r := range rows {
		if !priced[i] {
			result = append(result, r)
		}
	}
	return map[string]any{"media_info": info, "media_placement_info": result, "publication_date": date}
}

// A private, tenant-specific projection of the DocFlow media workbook.
func mediaDirectory(t uint64) []map[string]any {
	var refs []map[string]any
	raw, err := os.ReadFile("/opt/media-reference/" + strconv.FormatUint(t, 10) + ".json")
	if err != nil || json.Unmarshal(raw, &refs) != nil {
		return nil
	}
	return refs
}
func deliveryReference(refs []map[string]any, key string) map[string]any {
	var match map[string]any
	for _, r := range refs {
		alias := deliveryIdentity(deliveryString(r, "media"))
		if alias == "" || strings.TrimPrefix(alias, "the ") != strings.TrimPrefix(key, "the ") {
			continue
		}
		if match != nil {
			return nil
		}
		match = r
	}
	return match
}

func mediaDeliveries(data map[string]any, refs []map[string]any) []map[string]any {
	parts := map[string]map[string]any{}
	for _, kind := range []string{"media", "placements", "packages", "prices"} {
		items, _ := data[kind].([]any)
		for _, item := range items {
			r, _ := item.(map[string]any)
			key := deliveryIdentity(deliveryString(r, "media_name"))
			if ref := deliveryReference(refs, key); key != "" && ref != nil {
				key = deliveryIdentity(deliveryString(ref, "media"))
				normalized := make(map[string]any, len(r))
				for field, value := range r {
					normalized[field] = value
				}
				normalized["media_name"] = ref["media"]
				item = normalized
			}
			if parts[key] == nil {
				parts[key] = map[string]any{}
			}
			group, _ := parts[key][kind].([]any)
			parts[key][kind] = append(group, r)
		}
	}
	unnamed := parts[""]
	delete(parts, "")
	if len(parts) == 0 {
		return []map[string]any{mediaDelivery(data)}
	}
	keys := []string{}
	for key := range parts {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	out := []map[string]any{}
	for _, key := range keys {
		group := parts[key]
		if len(keys) == 1 {
			for kind, list := range unnamed {
				existing, _ := group[kind].([]any)
				group[kind] = append(existing, list.([]any)...)
			}
		}
		d := mediaDelivery(group)
		info := d["media_info"].(map[string]any)
		ref := deliveryReference(refs, key)
		if name := deliveryString(ref, "media"); name != "" {
			info["media"] = name
		}
		media, _ := group["media"].([]any)
		for _, item := range media {
			r, _ := item.(map[string]any)
			deliveryMap(info, r, map[string]string{"country": "region", "audience_gender": "Demographics"})
		}
		for _, field := range []string{"Group", "media type", "publisher_type", "region", "Currency", "website"} {
			deliveryMap(info, ref, map[string]string{field: field})
		}
		if site := deliveryString(info, "website"); site != "" {
			info["domain"] = deliveryDomain(site)
		}
		rows := d["media_placement_info"].([]map[string]any)
		currencies := map[string]bool{}
		for _, row := range rows {
			row["media_name"] = info["media"]
			if id := deliveryString(ref, "id"); id != "" {
				row["media_id"] = id
			}
			if row["currency"] == nil {
				note := deliveryString(row, "remark")
				for _, pair := range [][2]string{{"€", "EUR"}, {"£", "GBP"}} {
					if strings.Contains(note, "price="+pair[0]) {
						row["currency"] = pair[1]
					}
				}
			}
			if c := deliveryString(row, "currency"); c != "" {
				currencies[c] = true
			}
		}
		if len(currencies) == 1 && info["Currency"] == nil {
			for c := range currencies {
				info["Currency"] = c
			}
		}
		out = append(out, d)
	}
	return out
}

func deliveryPreview(d []map[string]any) any {
	if len(d) == 1 {
		return d[0]
	}
	return d
}
