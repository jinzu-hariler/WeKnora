package handler

import (
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func libraryHash(body []byte) string {
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}

// Whitespace and a leading BOM can differ across export formats. Keep
// punctuation, case and numbers: a small change may be a real revision.
func libraryText(text string) string {
	return strings.Join(strings.Fields(strings.TrimPrefix(text, "\uFEFF")), " ")
}

func libraryContentHash(text string) string {
	normalized := libraryText(text)
	if normalized == "" {
		return ""
	}
	return libraryHash([]byte(normalized))
}

func libraryVersions(db *gorm.DB, tenant uint64) *gorm.DB {
	return db.Table("document_library_versions v").
		Joins("JOIN document_library_documents d ON d.id=v.document_id AND d.tenant_id=v.tenant_id").
		Where("v.tenant_id=? AND d.recycled_at IS NULL", tenant)
}

// Exact bytes may also match an older revision. The user can restore that
// revision instead of silently appending another copy to the version chain.
func libraryDuplicate(db *gorm.DB, tenant uint64, file, content string) (*documentLibraryCandidate, error) {
	for _, key := range []struct{ column, value, kind string }{{"v.file_hash", file, "file"}, {"v.content_hash", content, "content"}} {
		if key.value == "" {
			continue
		}
		var row documentLibraryCandidate
		result := libraryVersions(db, tenant).
			Select("v.document_id,d.title,d.current_version AS version,v.version AS matched_version,v.file_name").
			Where(key.column+" = ?", key.value).Order("v.created_at DESC").Limit(1).Scan(&row)
		if result.Error != nil {
			return nil, result.Error
		}
		if result.RowsAffected > 0 {
			row.Kind = key.kind
			row.MatchPercent = 100
			return &row, nil
		}
	}
	return nil, nil
}

var librarySuffix = regexp.MustCompile(`(?i)(?:[\s._()（）-]*(?:v(?:er(?:sion)?)?\s*\d+(?:\.\d+)*|第?\d+版|最新(?:版)?|修订版|更新版|终稿|20\d{2}年?版)[\s._()（）-]*)+$`)

func libraryStem(name string) string {
	stem := strings.ToLower(strings.TrimSpace(strings.TrimSuffix(filepath.Base(name), filepath.Ext(name))))
	return strings.Join(strings.Fields(librarySuffix.ReplaceAllString(stem, "")), "")
}

// Multiset Dice on overlapping sequences. Isolated shared words cannot
// establish identity. Count occurrences so repeated boilerplate is bounded.
func libraryDice(a, b string, n int) int {
	if a == "" || b == "" {
		return 0
	}
	if a == b {
		return 100
	}
	left, right := []rune(a), []rune(b)
	if len(left) < n || len(right) < n {
		return 0
	}
	counts := make(map[string]int)
	for i := n; i <= len(left); i++ {
		counts[string(left[i-n:i])]++
	}
	common := 0
	for i := n; i <= len(right); i++ {
		key := string(right[i-n : i])
		if counts[key] > 0 {
			counts[key]--
			common++
		}
	}
	return 200 * common / (len(left) + len(right) - 2*n + 2)
}

func libraryOutline(text string) string {
	var lines []string
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "#") {
			lines = append(lines, strings.TrimLeft(line, "# "))
		}
		if len(lines) >= 100 {
			break
		}
	}
	return strings.Join(lines, "\n")
}

func libraryScore(name, oldName, text, oldText string) int {
	a, b := libraryText(text), libraryText(oldText)
	if a == "" || b == "" {
		return 0
	}
	if a == b {
		return 100
	}
	// Avoid materializing unbounded shingle maps for very large extractions.
	// Exact matches are handled separately using the full content digest.
	if len(a) > 1000000 || len(b) > 1000000 {
		if min(len(a), len(b))*100 < max(len(a), len(b))*80 {
			return 0
		}
		sample := func(s string) string {
			var parts []string
			for i := 0; i < 8; i++ {
				start := (len(s) - 24000) * i / 7
				parts = append(parts, strings.ToValidUTF8(s[start:start+24000], ""))
			}
			return strings.Join(parts, "\n")
		}
		a, b = sample(a), sample(b)
	}
	left, right := libraryStem(name), libraryStem(oldName)
	title := libraryDice(left, right, 2)
	body := libraryDice(a, b, 5)
	if body < 60 {
		return 0
	}
	structure := body
	if x, y := libraryOutline(text), libraryOutline(oldText); x != "" && y != "" {
		structure = libraryDice(x, y, 2)
	}
	identity := 0
	if left != "" && left == right {
		identity = 100
	}
	score := (50*body + 25*title + 15*structure + 10*identity) / 100
	// A substantially renamed, almost identical long text merits review.
	if body >= 97 && len([]rune(a)) >= 100 && len([]rune(b)) >= 100 {
		score = max(score, body)
	}
	return min(99, score)
}

func (h *DocumentLibraryHandler) libraryMatches(c *gin.Context, name, parsed string) ([]documentLibraryCandidate, error) {
	rows := []documentLibraryCandidate{}
	tenant := documentLibraryTenant(c)
	db := h.db.WithContext(c.Request.Context())
	terms := documentLibraryTerms(parsed)
	if len(terms) == 0 {
		return rows, nil
	}
	// Use a bounded shortlist only for fuzzy matches. Exact checks run first.
	var matches []struct {
		DocumentID     string
		Title          string
		Version        int
		FileName       string
		SearchTextPath string
		MatchedTerms   int
	}
	err := libraryVersions(db, tenant).
		Joins("JOIN document_library_terms t ON t.document_id=v.document_id AND t.version=v.version AND t.tenant_id=v.tenant_id").
		Select("v.document_id,d.title,v.version,v.file_name,v.search_text_path,COUNT(*) AS matched_terms").
		Where("v.version=d.current_version AND t.term IN ? AND v.search_text_path<>''", terms).
		Group("v.document_id,d.title,v.version,v.file_name,v.search_text_path").
		Order("matched_terms DESC").Limit(20).Scan(&matches).Error
	if err != nil {
		return nil, err
	}
	for _, m := range matches {
		if m.MatchedTerms*100 < len(terms)*40 {
			continue
		}
		data, err := h.readStoredObject(c, tenant, m.SearchTextPath)
		if err != nil {
			continue
		}
		score := libraryScore(name, m.FileName, parsed, string(data))
		if score < 75 {
			continue
		}
		kind := "version"
		if score == 100 {
			kind = "content"
		}
		rows = append(rows, documentLibraryCandidate{DocumentID: m.DocumentID, Title: m.Title, Version: m.Version, MatchedVersion: m.Version, FileName: m.FileName, MatchPercent: score, MatchedTerms: m.MatchedTerms, ExtractedText: excerpt(string(data), 260), Kind: kind})
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].MatchPercent > rows[j].MatchPercent })
	return rows, nil
}
