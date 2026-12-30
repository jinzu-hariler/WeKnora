package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/infrastructure/docparser"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const maxDocumentLibraryUploadSize = 100 << 20

var documentRuleNumberPattern = regexp.MustCompile(`(?:¥|￥)?\s*\d+(?:,\d{3})*(?:\.\d+)?\s*(?:元|天|日|小时|年|月|%|％)?`)

type documentRuleConflict struct {
	DocumentID     string `json:"document_id"`
	Title          string `json:"title"`
	Version        int    `json:"version"`
	FileName       string `json:"file_name"`
	ExistingClause string `json:"existing_clause"`
	UploadedClause string `json:"uploaded_clause"`
	Reason         string `json:"reason"`
}

type DocumentLibraryHandler struct {
	models           interfaces.ModelService
	routingSlots     chan struct{}
	cfg              *config.Config
	db               *gorm.DB
	fileService      interfaces.FileService
	tenantService    interfaces.TenantService
	storageResolver  interfaces.StorageBackendResolver
	documentReader   interfaces.DocumentReader
	kbService        interfaces.KnowledgeBaseService
	kbShares         interfaces.KBShareService
	knowledgeService interfaces.KnowledgeService
}

func NewDocumentLibraryHandler(
	cfg *config.Config,
	db *gorm.DB,
	fileService interfaces.FileService,
	tenantService interfaces.TenantService,
	storageResolver interfaces.StorageBackendResolver,
	documentReader interfaces.DocumentReader,
	kbService interfaces.KnowledgeBaseService,
	kbShares interfaces.KBShareService,
	knowledgeService interfaces.KnowledgeService,
	models interfaces.ModelService,
) *DocumentLibraryHandler {
	h := &DocumentLibraryHandler{
		models: models, routingSlots: make(chan struct{}, 2),
		cfg: cfg, db: db, fileService: fileService, tenantService: tenantService,
		storageResolver: storageResolver, documentReader: documentReader,
		kbService: kbService, knowledgeService: knowledgeService, kbShares: kbShares,
	}
	go h.backfillPendingComparisons()
	if h.models != nil {
		go h.routeLoop()
	}
	return h
}

type documentLibraryCandidate struct {
	Kind           string `json:"kind"`
	MatchedVersion int    `json:"matched_version"`
	DocumentID     string `json:"document_id"`
	Title          string `json:"title"`
	Version        int    `json:"version"`
	FileName       string `json:"file_name"`
	MatchedTerms   int    `json:"matched_terms"`
	MatchPercent   int    `json:"match_percent"`
	ExtractedText  string `json:"excerpt,omitempty"`
}

func documentLibraryTenant(c *gin.Context) uint64 {
	if g := sharedLibrary(c); g != nil {
		return g.Source
	}
	value, _ := c.Get(types.TenantIDContextKey.String())
	id, _ := value.(uint64)
	return id
}

func documentLibraryFileService(c *gin.Context, tenantID uint64, objectPath string, global interfaces.FileService,
	tenants interfaces.TenantService, resolver interfaces.StorageBackendResolver) (interfaces.FileService, error) {
	ctx := types.WithExecutionTenant(c.Request.Context(), tenantID)
	tenant, err := tenants.GetTenantByID(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	provider := ""
	backendID := ""
	if tenant != nil && tenant.StorageEngineConfig != nil {
		provider = strings.TrimSpace(tenant.StorageEngineConfig.DefaultProvider)
	}
	if objectPath != "" {
		if storedBackendID, _, ok := types.ParseStorageBackendPath(objectPath); ok {
			backendID = storedBackendID
		} else if schemeEnd := strings.Index(objectPath, "://"); schemeEnd > 0 {
			provider = strings.ToLower(objectPath[:schemeEnd])
		}
	}
	if resolver != nil && tenant != nil {
		resolved, _, resolveErr := resolver.ResolveFileService(ctx, tenant, backendID, provider, os.Getenv("LOCAL_STORAGE_BASE_DIR"))
		if resolveErr == nil && resolved != nil {
			return resolved, nil
		}
		if resolveErr != nil && (provider != "" || backendID != "") {
			return nil, resolveErr
		}
	}
	if global == nil {
		return nil, fmt.Errorf("file storage is not configured")
	}
	return global, nil
}

// List returns the current version of each document in the active workspace.
func (h *DocumentLibraryHandler) List(c *gin.Context) {
	tenantID := documentLibraryTenant(c)
	query := strings.TrimSpace(c.Query("query"))
	dbQuery := h.db.WithContext(c.Request.Context()).Table("document_library_documents AS d").Where("d.tenant_id = ?", tenantID)
	if libraryViewer(c) {
		dbQuery = dbQuery.Select(`d.id,d.tenant_id,CASE WHEN d.current_version=d.effective_version THEN d.title ELSE v.file_name END AS title,d.effective_version,d.effective_version AS current_version,d.folder_path,
    v.file_name,v.file_type,v.file_size,v.parse_status,v.created_at AS version_created_at,v.created_at AS updated_at,d.created_at`).
			Joins("JOIN document_library_versions AS v ON v.document_id=d.id AND v.tenant_id=d.tenant_id AND v.version=d.effective_version").
			Where("d.effective_version>0 AND d.purging=? AND v.parse_status='ready' AND v.approval_status<>'review'", false)
	} else {
		dbQuery = dbQuery.Select(`d.id, d.tenant_id, d.title, d.source_info, d.business_metadata, d.routing, d.effective_version, d.folder_path, d.recycled_at, d.purging, d.revision,
 (SELECT username FROM users WHERE id=d.recycled_by) AS deleted_by,
 (SELECT COUNT(*) FROM document_library_links l WHERE l.document_id=d.id AND l.tenant_id=d.tenant_id) AS link_count,
 (SELECT COUNT(*) FROM document_library_links l WHERE l.document_id=d.id AND l.tenant_id=d.tenant_id AND (l.sync_status='failed' OR (d.effective_version>0 AND l.synced_version<>d.effective_version AND l.pending_version<>d.effective_version))) AS failed_count,
 (SELECT COUNT(*) FROM document_library_links l WHERE l.document_id=d.id AND l.tenant_id=d.tenant_id AND l.synced_version=d.effective_version AND d.effective_version>0 AND l.sync_status='synced') AS synced_count, d.current_version, d.tags, d.created_by, d.created_at, d.updated_at, v.file_name, v.file_type, v.file_size, v.file_hash, v.review_note, v.parse_status, v.created_at AS version_created_at`).
			Joins("LEFT JOIN document_library_versions AS v ON v.document_id = d.id AND v.tenant_id = d.tenant_id AND v.version = d.current_version")
	}
	if c.Query("view") == "trash" {
		if !libraryEditor(c) {
			revisionError(c, 403, "无权访问回收站")
			return
		}
		dbQuery = dbQuery.Where("d.recycled_at IS NOT NULL")
	} else {
		dbQuery = dbQuery.Where("d.recycled_at IS NULL")
	}
	offset, _ := strconv.Atoi(c.Query("offset"))
	if offset < 0 {
		offset = 0
	}
	if query != "" {
		like := "%" + strings.ReplaceAll(strings.ReplaceAll(query, "%", "\\%"), "_", "\\_") + "%"
		if sharedLibrary(c) != nil {
			dbQuery = dbQuery.Where("(d.current_version=d.effective_version AND d.title LIKE ?) OR v.file_name LIKE ?", like, like)
		} else {
			dbQuery = dbQuery.Where("d.title LIKE ? OR v.file_name LIKE ? OR CAST(d.tags AS TEXT) LIKE ? OR d.business_metadata LIKE ?", like, like, like, like)
		}
	}
	rows := []map[string]any{}
	if err := dbQuery.Session(&gorm.Session{}).Order("d.updated_at DESC,d.id").Offset(offset).Limit(501).Find(&rows).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "文档列表读取失败"})
		return
	}
	more := len(rows) > 500
	if more {
		rows = rows[:500]
	}
	allowed := h.libraryKBs(c)
	if len(rows) > 0 && c.Query("view") != "trash" {
		// Reconcile only links on the visible page; no per-row knowledge queries.
		ids := make([]any, 0, len(rows))
		for _, row := range rows {
			ids = append(ids, row["id"])
		}
		var pending []types.DocumentLibraryLink
		db := h.db.WithContext(c.Request.Context())
		if err := db.Where("tenant_id=? AND document_id IN ? AND sync_status='processing'", tenantID, ids).Find(&pending).Error; err != nil {
			revisionError(c, 500, "同步状态读取失败")
			return
		}
		if h.refreshDocumentLibraryLinks(c, tenantID, pending) {
			// Reuse the same aggregate predicates after a terminal transition.
			var refreshed []map[string]any
			if err := dbQuery.Session(&gorm.Session{}).Order("d.updated_at DESC,d.id").Where("d.id IN ?", ids).Find(&refreshed).Error; err != nil {
				revisionError(c, 500, "同步状态读取失败")
				return
			}
			rows = refreshed
		}
		var links []struct {
			DocumentID, KnowledgeBaseID, Name, SyncStatus   string
			SyncedVersion, PendingVersion, EffectiveVersion int
		}
		err := h.db.WithContext(c.Request.Context()).Table("document_library_links AS l").
			Select("l.document_id, l.knowledge_base_id, kb.name, l.sync_status, l.synced_version,l.pending_version,d.effective_version").
			Joins("JOIN document_library_documents d ON d.id=l.document_id AND d.tenant_id=l.tenant_id").
			Joins("JOIN knowledge_bases kb ON kb.id=l.knowledge_base_id AND kb.tenant_id=l.tenant_id AND kb.deleted_at IS NULL").
			Where("l.tenant_id = ? AND l.document_id IN ?", tenantID, ids).
			Order("l.created_at, l.id").Scan(&links).Error
		if err != nil && sharedLibrary(c) != nil {
			revisionError(c, 500, "关联读取失败")
			return
		}
		if err == nil {
			failed, synced := map[string]int{}, map[string]int{}
			needsRetry := map[string]bool{}
			linked := make(map[string][]string)
			names := make(map[string][]string)
			for _, link := range links {
				if sharedLibrary(c) != nil {
					failure := link.SyncStatus == "failed" || (link.EffectiveVersion > 0 && link.SyncedVersion != link.EffectiveVersion && link.PendingVersion != link.EffectiveVersion)
					if failure {
						needsRetry[link.DocumentID] = true
					}
					if _, ok := allowed[link.KnowledgeBaseID]; !ok {
						continue
					}
					if failure {
						failed[link.DocumentID]++
					}
					if link.SyncStatus == "synced" && link.SyncedVersion == link.EffectiveVersion && link.EffectiveVersion > 0 {
						synced[link.DocumentID]++
					}
				}
				linked[link.DocumentID] = append(linked[link.DocumentID], link.KnowledgeBaseID)
				names[link.DocumentID] = append(names[link.DocumentID], link.Name)
			}
			for _, row := range rows {
				if sharedLibrary(c) != nil {
					id := fmt.Sprint(row["id"])
					// A shared administrator can retry all failed managed copies
					// without learning the names or count of private targets.
					if libraryApprover(c) {
						row["needs_sync_retry"] = needsRetry[id]
					}
					row["link_count"] = len(linked[id])
					row["synced_count"] = synced[id]
					row["failed_count"] = failed[id]
				}
				row["link_ids"] = append([]string{}, linked[fmt.Sprint(row["id"])]...)
				row["link_names"] = append([]string{}, names[fmt.Sprint(row["id"])]...)
			}
		}
	}
	for _, row := range rows {
		if fmt.Sprint(row["effective_version"]) == fmt.Sprint(row["current_version"]) {
			delete(row, "review_note")
		}
		if sharedLibrary(c) != nil {
			for _, key := range []string{"source_info", "business_metadata", "routing", "tags"} {
				delete(row, key)
			}
			if c.Query("view") == "trash" {
				for _, key := range []string{"link_count", "failed_count", "synced_count"} {
					delete(row, key)
				}
			}
			continue
		}
		raw, _ := row["source_info"].(string)
		delete(row, "source_info")
		var source librarySourceInfo
		if raw != "" && json.Unmarshal([]byte(raw), &source) == nil {
			row["source"] = source
		}
	}
	settings := h.listRouting(c, rows)
	c.JSON(http.StatusOK, gin.H{"success": true, "data": rows, "routing": settings, "has_more": more, "workspace": true, "direct_activation": true, "can_purge": canPurge(c.Request.Context(), tenantID), "can_manage": libraryEditor(c), "can_approve": libraryApprover(c), "shared_targets": allowed})
}

// Candidates parses a pending upload and retrieves likely previous documents
// through the term index. It only scores the rows returned by the index.
func (h *DocumentLibraryHandler) Candidates(c *gin.Context) {
	file, header, err := c.Request.FormFile("file")
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "请选择要上传的文件"})
		return
	}
	defer file.Close()
	if header.Size > maxDocumentLibraryUploadSize {
		c.JSON(http.StatusRequestEntityTooLarge, gin.H{"success": false, "message": "文件不能超过 100 MB"})
		return
	}
	body, err := io.ReadAll(io.LimitReader(file, maxDocumentLibraryUploadSize+1))
	if err != nil || len(body) > maxDocumentLibraryUploadSize {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "文件读取失败或文件过大"})
		return
	}
	h.candidatesForBody(c, header.Filename, body)
}

func (h *DocumentLibraryHandler) candidatesForBody(c *gin.Context, name string, body []byte) {
	result, preview, err := h.compareLibraryBody(c, name, body, &libraryWrite{})
	if err != nil {
		revisionError(c, 500, "候选文档检索失败")
		return
	}
	if c.PostForm("include_preview") != "true" || len(result.Data) == 0 {
		preview = ""
	}
	c.Header("Cache-Control", "no-store")
	sendComparison(c, result, preview)
}

func (h *DocumentLibraryHandler) compareLibraryBody(c *gin.Context, name string, body []byte, in *libraryWrite) (*pendingComparison, string, error) {
	db := h.db.WithContext(c.Request.Context())
	tenant := documentLibraryTenant(c)
	fileHash := libraryHash(body)
	rows := []documentLibraryCandidate{}
	duplicate, err := libraryDuplicate(db, tenant, fileHash, "")
	contentHash := ""
	var preview string
	if err == nil && duplicate == nil {
		parsed, parseErr := in.parse(h, c, name, body)
		if parseErr == nil {
			contentHash = libraryContentHash(parsed)
			preview = parsed
			duplicate, err = libraryDuplicate(db, tenant, "", contentHash)
			if err == nil && duplicate == nil {
				rows, err = h.libraryMatches(c, name, parsed)
			}
		}
	}
	if err != nil {
		return nil, "", err
	}
	if duplicate != nil {
		rows = append(rows, *duplicate)
	}
	status := "unmatched"
	if contentHash == "" {
		status = "parse_failed"
	}
	if len(rows) > 0 && rows[0].MatchPercent >= 80 {
		status = "matched"
	}
	preview, truncated := libraryPreview(preview)
	return &pendingComparison{Data: rows, FileHash: fileHash, ContentHash: contentHash, Status: status, Truncated: truncated}, preview, nil
}

// PossibleConflicts returns related clauses for review. Only explicit business rules can hold a release.
func (h *DocumentLibraryHandler) PossibleConflicts(c *gin.Context) {
	file, header, err := c.Request.FormFile("file")
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "请选择要上传的文件"})
		return
	}
	defer file.Close()
	if header.Size > maxDocumentLibraryUploadSize {
		c.JSON(http.StatusRequestEntityTooLarge, gin.H{"success": false, "message": "文件不能超过 100 MB"})
		return
	}
	body, err := io.ReadAll(io.LimitReader(file, maxDocumentLibraryUploadSize+1))
	if err != nil || len(body) > maxDocumentLibraryUploadSize {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "文件读取失败或文件过大"})
		return
	}
	content, err := h.readDocument(c, header.Filename, body)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{"success": true, "data": []documentRuleConflict{}})
		return
	}
	terms := documentLibraryTerms(content)
	if len(terms) == 0 {
		c.JSON(http.StatusOK, gin.H{"success": true, "data": []documentRuleConflict{}})
		return
	}
	results, err := h.ruleCandidates(c, terms, content, false)
	if err != nil {
		revisionError(c, 500, "规定比对失败")
		return
	}
	c.JSON(200, gin.H{"success": true, "data": results})
}
func (h *DocumentLibraryHandler) ruleCandidates(c *gin.Context, terms []string, content string, strict bool) ([]documentRuleConflict, error) {
	type matchRow struct {
		DocumentID string
		Title      string
		Version    int
		FileName   string
	}
	var candidates []matchRow
	tenantID := documentLibraryTenant(c)
	err := h.db.WithContext(c.Request.Context()).Table("document_library_terms AS t").
		Select("d.id AS document_id, d.title, d.effective_version AS version, v.file_name").
		Joins("JOIN document_library_documents AS d ON d.id = t.document_id AND d.tenant_id = t.tenant_id").
		Joins("JOIN document_library_versions AS v ON v.tenant_id=d.tenant_id AND v.document_id = d.id AND v.version = d.effective_version").
		Where("t.tenant_id = ? AND d.recycled_at IS NULL AND t.version = d.effective_version AND t.term IN ?", tenantID, terms).
		Group("d.id, d.title, d.effective_version, v.file_name").
		Order("COUNT(DISTINCT t.term) DESC").Limit(20).Find(&candidates).Error
	if err != nil {
		return nil, err
	}
	var results []documentRuleConflict
	for _, candidate := range candidates {
		var version types.DocumentLibraryVersion
		if err := h.db.WithContext(c.Request.Context()).
			Where("tenant_id=? AND document_id = ? AND version = ?", tenantID, candidate.DocumentID, candidate.Version).First(&version).Error; err != nil {
			return nil, err
		}
		storedText, err := h.readStoredObject(c, tenantID, version.SearchTextPath)
		if err != nil {
			return nil, err
		}
		if strict {
			if reason := businessConflict(string(storedText), content); reason != "" {
				return []documentRuleConflict{{DocumentID: candidate.DocumentID, Title: candidate.Title, Version: candidate.Version, Reason: reason}}, nil
			}
			continue
		}
		results = append(results, compareDocumentRules(candidate.DocumentID, candidate.Title,
			candidate.Version, candidate.FileName, string(storedText), content)...)
		if len(results) >= 20 {
			break
		}
	}
	return results, nil
}

func numericRuleLines(content string) []string {
	var lines []string
	for _, raw := range strings.Split(content, "\n") {
		line := strings.TrimSpace(raw)
		if len(businessRules(line)) > 0 {
			lines = append(lines, line)
			if len(lines) >= 100 {
				break
			}
			continue
		}
		if len([]rune(line)) < 8 || len([]rune(line)) > 500 || !documentRuleNumberPattern.MatchString(line) {
			continue
		}
		if !strings.ContainsAny(line, "不得必须应当须不超过上限下限期限标准元天日月年%") &&
			!strings.Contains(strings.ToLower(line), "must") && !strings.Contains(strings.ToLower(line), "maximum") && !strings.Contains(strings.ToLower(line), "within") {
			continue
		}
		lines = append(lines, line)
		if len(lines) >= 100 {
			break
		}
	}
	return lines
}

func clausesMayConflict(left, right string) bool {
	if len(businessRules(left)) > 0 || len(businessRules(right)) > 0 {
		return businessConflict(left, right) != ""
	}
	leftNumbers := documentRuleNumberPattern.FindAllString(left, -1)
	rightNumbers := documentRuleNumberPattern.FindAllString(right, -1)
	if len(leftNumbers) == 0 || len(rightNumbers) == 0 {
		return false
	}
	leftSet := make(map[string]struct{}, len(leftNumbers))
	for _, value := range leftNumbers {
		leftSet[normalizeDocumentRuleNumber(value)] = struct{}{}
	}
	sameValues := len(leftSet) == len(rightNumbers)
	for _, value := range rightNumbers {
		if _, exists := leftSet[normalizeDocumentRuleNumber(value)]; !exists {
			sameValues = false
			break
		}
	}
	if sameValues {
		return false
	}
	leftTerms := nonNumericDocumentTerms(left)
	rightTerms := nonNumericDocumentTerms(right)
	shared := 0
	for term := range leftTerms {
		if _, exists := rightTerms[term]; exists {
			shared++
		}
	}
	return shared >= 2
}

func normalizeDocumentRuleNumber(value string) string {
	return strings.NewReplacer(",", "", " ", "").Replace(value)
}

func compareDocumentRules(documentID, title string, version int, fileName, existingText, uploadedText string) []documentRuleConflict {
	var conflicts []documentRuleConflict
	for _, existingClause := range numericRuleLines(existingText) {
		for _, uploadedClause := range numericRuleLines(uploadedText) {
			if clausesMayConflict(existingClause, uploadedClause) {
				conflicts = append(conflicts, documentRuleConflict{
					DocumentID: documentID, Title: title, Version: version, FileName: fileName,
					ExistingClause: existingClause, UploadedClause: uploadedClause,
					Reason: "相关条款不同，请核对适用范围和生效时间",
				})
				if len(conflicts) >= 20 {
					return conflicts
				}
			}
		}
	}
	return conflicts
}

func nonNumericDocumentTerms(content string) map[string]struct{} {
	terms := make(map[string]struct{})
	for _, term := range documentLibraryTerms(documentRuleNumberPattern.ReplaceAllString(content, "")) {
		containsLetter := false
		for _, char := range term {
			if unicode.IsLetter(char) {
				containsLetter = true
				break
			}
		}
		if containsLetter {
			terms[term] = struct{}{}
		}
	}
	return terms
}

// Upload stores original bytes in the tenant's object storage and appends one
// immutable version to a document. document_id is omitted for a new document.
func (h *DocumentLibraryHandler) Upload(c *gin.Context) {
	name, body, ok := libraryUploadBody(c)
	if ok {
		h.saveLibraryVersion(c, name, body, nil)
	}
}

func libraryUploadBody(c *gin.Context) (string, []byte, bool) {
	file, header, err := c.Request.FormFile("file")
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "请选择要上传的文件"})
		return "", nil, false
	}
	defer file.Close()
	if header.Size <= 0 || header.Size > maxDocumentLibraryUploadSize {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "文件大小必须大于 0 且不能超过 100 MB"})
		return "", nil, false
	}
	body, err := io.ReadAll(io.LimitReader(file, maxDocumentLibraryUploadSize+1))
	if err != nil || len(body) == 0 || len(body) > maxDocumentLibraryUploadSize {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "文件读取失败或文件过大"})
		return "", nil, false
	}
	return filepath.Base(header.Filename), body, true
}

func (h *DocumentLibraryHandler) saveLibraryVersion(c *gin.Context, name string, body []byte, pending *pendingUpload) {
	documentID := strings.TrimSpace(c.PostForm("document_id"))
	pathDocumentID := strings.TrimSpace(c.Param("id"))
	if pathDocumentID != "" && documentID != "" && documentID != pathDocumentID {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "文档版本路径和请求内容不一致"})
		return
	}
	if pathDocumentID != "" {
		documentID = pathDocumentID
	}
	result, status, err := h.writeLibraryVersion(c, name, body, pending, libraryWrite{
		documentID: documentID, title: strings.TrimSpace(c.PostForm("title")), folder: c.PostForm("folder"),
		baseVersion: c.PostForm("base_version"), confirmContent: c.PostForm("confirm_content"),
	})
	if err != nil {
		revisionError(c, status, err.Error())
		return
	}
	c.JSON(status, gin.H{"success": true, "data": result})
}

type libraryWrite struct {
	documentID, title, folder, baseVersion, confirmContent string
	sourceKey, sourceInfo                                  string
	parsed                                                 *string
	parseErr                                               error
}

// A source item is compared and then written or staged in the same run.
// Keep its parser result local to this original, including a failed parse.
func (in *libraryWrite) parse(h *DocumentLibraryHandler, c *gin.Context, name string, body []byte) (string, error) {
	if in.parsed == nil {
		text, err := h.readDocument(c, name, body)
		in.parsed, in.parseErr = &text, err
	}
	return *in.parsed, in.parseErr
}

type libraryWriteResult struct {
	Document    *types.DocumentLibraryDocument `json:"document,omitempty"`
	Version     *types.DocumentLibraryVersion  `json:"version,omitempty"`
	SyncFailed  bool                           `json:"sync_failed"`
	Duplicate   *documentLibraryCandidate      `json:"duplicate,omitempty"`
	ContentHash string                         `json:"content_hash,omitempty"`
}

func (h *DocumentLibraryHandler) writeLibraryVersion(c *gin.Context, name string, body []byte, pending *pendingUpload, in libraryWrite) (libraryWriteResult, int, error) {
	failure := func(status int, msg string) (libraryWriteResult, int, error) {
		return libraryWriteResult{}, status, errors.New(msg)
	}
	tenantID, documentID := documentLibraryTenant(c), in.documentID
	title := in.title
	if title == "" {
		title = strings.TrimSuffix(name, filepath.Ext(name))
	}
	var document types.DocumentLibraryDocument
	if documentID != "" {
		if err := h.db.WithContext(c.Request.Context()).Where("tenant_id = ? AND id = ? AND recycled_at IS NULL", tenantID, documentID).First(&document).Error; err != nil {
			return failure(http.StatusNotFound, "文档不存在")
		}
		if in.title == "" {
			title = document.Title
		}
	} else {
		rawFolder := in.folder
		if pending != nil {
			rawFolder = pending.FolderPath
		}
		folder, ok := libraryFolder(rawFolder)
		if !ok {
			return failure(400, "目录无效")
		}
		document = types.DocumentLibraryDocument{ID: uuid.NewString(), TenantID: tenantID, Title: title, Tags: "[]", FolderPath: folder}
	}
	if pending != nil && pending.SourceKey != "" {
		in.sourceKey, in.sourceInfo = pending.SourceKey, pending.SourceInfo
		// Saving a held update separately must not move the binding away
		// from the original document or collide with its unique source key.
		var bound types.DocumentLibraryDocument
		if err := h.db.WithContext(c.Request.Context()).Select("id").
			Where("tenant_id=? AND source_key=?", tenantID, in.sourceKey).Limit(1).Find(&bound).Error; err != nil {
			return failure(500, "无法核对知识源关联")
		}
		if bound.ID != "" && bound.ID != documentID {
			if documentID != "" {
				return failure(409, "这份原件已关联其他文档，请核对原文档或另存为新文档")
			}
			in.sourceKey = ""
		}
	}
	if in.sourceKey != "" && document.SourceKey != "" && document.SourceKey != in.sourceKey {
		return failure(409, "该文档已由其他知识源管理，请单独保存")
	}
	parsed, parseErr := in.parse(h, c, name, body)
	fileHash := libraryHash(body)
	contentHash := libraryContentHash(parsed)
	if parseErr != nil {
		contentHash = ""
	}
	if expected := in.baseVersion; (expected != "" || (sharedLibrary(c) != nil && documentID != "")) && expected != strconv.Itoa(document.CurrentVersion) {
		return failure(409, "目标文档已更新，请重新核对版本")
	}
	uploadID := uuid.NewString()
	versionNumber := document.CurrentVersion + 1
	libraryAuditTarget(c, document.ID, versionNumber)
	storage, err := documentLibraryFileService(c, tenantID, "", h.fileService, h.tenantService, h.storageResolver)
	if err != nil {
		return failure(http.StatusBadRequest, "无法连接文档存储")
	}
	var objectPath string
	if pending != nil {
		// Transfer ownership only when the version transaction commits.
		objectPath = pending.ObjectPath
	} else {
		storageName := fmt.Sprintf("doclib-%s-v%d-%s", uploadID, versionNumber, name)
		objectPath, err = storage.SaveBytes(c.Request.Context(), body, tenantID, storageName, false)
		if err != nil {
			return failure(http.StatusBadGateway, "文件写入对象存储失败")
		}
	}
	searchTextPath := ""
	if strings.TrimSpace(parsed) != "" {
		searchTextPath, err = storage.SaveBytes(c.Request.Context(), []byte(parsed), tenantID,
			fmt.Sprintf("doclib-%s-v%d-search.txt", uploadID, versionNumber), false)
		if err != nil {
			if pending == nil {
				_ = storage.DeleteFile(c.Request.Context(), objectPath)
			}
			return failure(http.StatusBadGateway, "文档检索文本保存失败")
		}
	}
	userID, _ := c.Get(types.UserIDContextKey.String())
	createdBy, _ := userID.(string)
	parseStatus := "ready"
	if parseErr != nil || strings.TrimSpace(parsed) == "" {
		parseStatus = "parse_failed"
	}
	version := types.DocumentLibraryVersion{
		ID: uploadID, DocumentID: document.ID, TenantID: tenantID, Version: versionNumber,
		FileName: name, FileType: strings.TrimPrefix(strings.ToLower(filepath.Ext(name)), "."),
		FileSize: int64(len(body)), FileHash: fileHash, ContentHash: contentHash, ObjectPath: objectPath,
		SearchTextPath: searchTextPath, ParseStatus: parseStatus, CreatedBy: createdBy,
	}
	if parseStatus == "ready" {
		h.prepareParsedVersion(c, &version, parsed)
	}
	var duplicate *documentLibraryCandidate
	duplicateFound := errors.New("duplicate upload")
	txErr := h.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		// Concurrent batches may both pass preflight. Serialize competing
		// writes by digest until commit, including across backend processes.
		if tx.Dialector.Name() == "postgres" {
			for _, key := range []string{"file:" + fileHash, "text:" + contentHash} {
				if key == "text:" {
					continue
				}
				if err := tx.Exec("SELECT pg_advisory_xact_lock(hashtextextended(?, 0))", fmt.Sprint(tenantID, ":", key)).Error; err != nil {
					return err
				}
			}
		}
		if err := recheckLibrary(c, tx, types.OrgRoleEditor); err != nil {
			return err
		}
		if documentID != "" {
			var current types.DocumentLibraryDocument
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id,current_version,revision").Where("tenant_id=? AND id=? AND recycled_at IS NULL", tenantID, documentID).Take(&current).Error; err != nil {
				return err
			}
			if current.CurrentVersion != document.CurrentVersion || current.Revision != document.Revision {
				return gorm.ErrRecordNotFound
			}
		}
		if err := consumePending(tx, tenantID, fileHash, pending); err != nil {
			return err
		}
		var lookupErr error
		duplicate, lookupErr = libraryDuplicate(tx, tenantID, fileHash, contentHash)
		if lookupErr != nil {
			return lookupErr
		}
		if duplicate != nil && (duplicate.Kind == "file" || in.confirmContent != contentHash) {
			return duplicateFound
		}
		if document.CurrentVersion == 0 {
			document.CreatedBy = createdBy
			if err := tx.Create(&document).Error; err != nil {
				return err
			}
		}
		if err := tx.Create(&version).Error; err != nil {
			return err
		}
		if err := advanceLibraryVersion(tx, &document, &version, title); err != nil {
			return err
		}
		if in.sourceInfo != "" {
			// Provenance and the version must commit together, including after
			// a reviewer accepts a previously staged source item.
			var info librarySourceInfo
			if err := json.Unmarshal([]byte(in.sourceInfo), &info); err != nil {
				return err
			}
			info.Version = versionNumber
			document.SourceKey, document.SourceInfo = in.sourceKey, info.encode()
			if err := tx.Model(&document).Select("SourceKey", "SourceInfo").Updates(&document).Error; err != nil {
				return err
			}
		}
		return indexLibraryText(tx, version, parsed)
	})
	if txErr != nil {
		if pending == nil {
			_ = storage.DeleteFile(c.Request.Context(), objectPath)
		}
		if searchTextPath != "" {
			_ = storage.DeleteFile(c.Request.Context(), searchTextPath)
		}
		if errors.Is(txErr, errLibraryRevoked) {
			return failure(403, txErr.Error())
		}
		if errors.Is(txErr, gorm.ErrRecordNotFound) {
			return failure(409, "文档已变化，请刷新后重试")
		}
		if errors.Is(txErr, errReviewRequired) {
			return failure(409, "待核验状态已变化，请刷新后从「需要处理」核对文档")
		}
		if errors.Is(txErr, duplicateFound) {
			return libraryWriteResult{Duplicate: duplicate, ContentHash: contentHash}, http.StatusOK, nil
		}
		return failure(http.StatusInternalServerError, "文档版本记录保存失败")
	}
	syncFailed := version.EffectiveAt != nil && documentID != "" && h.syncLinkedKnowledgeBases(c, document.ID, versionNumber, body, version.FileName)

	h.routeUpload(c, version, documentID == "")
	version.ObjectPath = ""
	version.SearchTextPath = ""
	return libraryWriteResult{Document: &document, Version: &version, SyncFailed: syncFailed}, http.StatusCreated, nil
}

func (h *DocumentLibraryHandler) ListLinks(c *gin.Context) {
	tenantID := documentLibraryTenant(c)
	var document types.DocumentLibraryDocument
	if err := h.db.WithContext(c.Request.Context()).Where("tenant_id = ? AND id = ? AND recycled_at IS NULL", tenantID, c.Param("id")).First(&document).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "文档不存在"})
		return
	}
	if libraryViewer(c) && document.EffectiveVersion < 1 {
		revisionError(c, 404, "文档不存在")
		return
	}
	var links []types.DocumentLibraryLink
	if err := h.db.WithContext(c.Request.Context()).Where("tenant_id = ? AND document_id = ?", tenantID, document.ID).
		Order("created_at ASC").Find(&links).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "知识库关联读取失败"})
		return
	}
	h.refreshDocumentLibraryLinks(c, tenantID, links)
	type linkView struct {
		types.DocumentLibraryLink
		KnowledgeBaseName string `json:"knowledge_base_name"`
	}
	views := make([]linkView, 0, len(links))
	allowed := h.libraryKBs(c)
	for _, link := range links {
		if sharedLibrary(c) != nil {
			target, ok := allowed[link.KnowledgeBaseID]
			if !ok {
				continue
			}
			link.LastError = ""
			views = append(views, linkView{DocumentLibraryLink: link, KnowledgeBaseName: target.Name})
			continue
		}
		var kb types.KnowledgeBase
		_ = h.db.WithContext(c.Request.Context()).Select("id, name").Where("tenant_id = ? AND id = ?", tenantID, link.KnowledgeBaseID).First(&kb).Error
		views = append(views, linkView{DocumentLibraryLink: link, KnowledgeBaseName: kb.Name})
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": views})
}

func (h *DocumentLibraryHandler) refreshDocumentLibraryLinks(c *gin.Context, tenantID uint64, links []types.DocumentLibraryLink) bool {
	db := h.db.WithContext(c.Request.Context())
	ids := []string{}
	for _, l := range links {
		if l.SyncStatus == "processing" && l.PendingVersion > 0 {
			ids = append(ids, l.KnowledgeID)
		}
	}
	if len(ids) == 0 {
		return false
	}
	var copies []types.Knowledge
	if db.Select("id,knowledge_base_id,metadata,parse_status,error_message").Where("tenant_id=? AND id IN ?", tenantID, ids).Find(&copies).Error != nil {
		return false
	}
	byID := map[string]types.Knowledge{}
	for _, k := range copies {
		byID[k.ID] = k
	}
	changed := false
	for i, l := range links {
		if l.SyncStatus != "processing" || l.PendingVersion <= 0 {
			continue
		}
		k, ok := byID[l.KnowledgeID]
		m := k.GetMetadata()
		status, msg, synced := "failed", "关联副本不存在或版本不匹配", l.SyncedVersion
		if ok && k.KnowledgeBaseID == l.KnowledgeBaseID && m["document_library_id"] == l.DocumentID && m["document_library_version"] == fmt.Sprint(l.PendingVersion) {
			switch k.ParseStatus {
			case types.ParseStatusCompleted:
				status, msg, synced = "synced", "", l.PendingVersion
			case types.ParseStatusFailed, types.ParseStatusCancelled:
				msg = k.ErrorMessage
			default:
				continue
			}
		}
		result := db.Model(&types.DocumentLibraryLink{}).Where("tenant_id=? AND id=? AND knowledge_id=? AND pending_version=? AND sync_status='processing' AND updated_at=?", tenantID, l.ID, l.KnowledgeID, l.PendingVersion, l.UpdatedAt).
			Updates(map[string]any{"synced_version": synced, "pending_version": 0, "sync_status": status, "last_error": msg})
		if result.Error == nil && result.RowsAffected == 1 {
			links[i].SyncStatus = status
			links[i].LastError = msg
			links[i].SyncedVersion = synced
			links[i].PendingVersion = 0
			changed = true
		}
	}
	return changed
}

// Links are supplied in the request body or loaded from storage, so there is
// no :kb_id route guard. Recheck ownership and grant only the current KB for
// each write, including replacements initiated by a later activation.
func (h *DocumentLibraryHandler) linkWriteContext(c *gin.Context, kbID string) (context.Context, error) {
	ctx := c.Request.Context()
	kb, err := h.kbService.GetKnowledgeBaseByID(ctx, kbID)
	if err != nil || kb == nil || kb.ID != kbID || kb.TenantID != documentLibraryTenant(c) {
		return ctx, access.ErrNotFound
	}
	if sharedLibrary(c) != nil {
		if !libraryEditor(c) || h.kbShares == nil || kb.Type != types.KnowledgeBaseTypeDocument {
			return ctx, access.ErrForbidden
		}
		grant, err := access.ResolveKB(ctx, access.KBRequest{Caller: types.CallerFromContext(ctx)}, kb, types.OrgRoleEditor, h.kbShares, nil)
		if err != nil {
			return ctx, access.ErrForbidden
		}
		scoped := grant.Context(ctx)
		return scoped, access.RequireKBWrite(scoped, kb)
	}
	if err := middleware.EvaluateOwnershipOrRole(ctx, h.cfg, types.TenantRoleAdmin,
		func() (string, error) { return kb.CreatorID, nil }); err != nil {
		return ctx, access.ErrForbidden
	}
	grant, err := access.ResolveKB(ctx, middleware.KBAccessRequest(c), kb, types.OrgRoleEditor, nil, nil)
	if err != nil {
		return ctx, access.ErrForbidden
	}
	scoped := grant.Context(ctx)
	if err := access.RequireKBWrite(scoped, kb); err != nil {
		return ctx, err
	}
	return scoped, nil
}

// Only for a persisted managed copy or a validated automatic route target.
// The owner continues its own distribution without granting the member KB access.
func (h *DocumentLibraryHandler) managedLibraryWrite(c *gin.Context, kbID string) (context.Context, error) {
	if sharedLibrary(c) == nil {
		return h.linkWriteContext(c, kbID)
	}
	ctx := c.Request.Context()
	kb, err := h.kbService.GetKnowledgeBaseByID(ctx, kbID)
	if err != nil || kb == nil || kb.ID != kbID || kb.Type != types.KnowledgeBaseTypeDocument {
		return ctx, access.ErrForbidden
	}
	return access.WithKBTaskWrite(ctx, kb, documentLibraryTenant(c))
}

func (h *DocumentLibraryHandler) AddLink(c *gin.Context) {
	var request struct {
		Recommendation  string `json:"recommendation"`
		ExpectedVersion int    `json:"expected_version"`
		KnowledgeBaseID string `json:"knowledge_base_id" binding:"required"`
	}
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "请选择知识库"})
		return
	}
	if sharedLibrary(c) != nil && (request.ExpectedVersion <= 0 || request.Recommendation != "") {
		revisionError(c, 409, "请刷新后再关联当前版本")
		return
	}
	libraryAuditTarget(c, c.Param("id"), request.ExpectedVersion)
	code, link, message := h.createLibraryLink(c, c.Param("id"), request.KnowledgeBaseID, request.ExpectedVersion, request.Recommendation, false)
	if link == nil {
		revisionError(c, code, message)
		return
	}
	c.JSON(code, gin.H{"success": true, "data": link})
}

func (h *DocumentLibraryHandler) createLibraryLink(c *gin.Context, id, kbID string, expected int, job string, automatic bool) (int, *types.DocumentLibraryLink, string) {
	tenantID := documentLibraryTenant(c)
	var document types.DocumentLibraryDocument
	if err := h.db.WithContext(c.Request.Context()).Where("tenant_id = ? AND id = ? AND recycled_at IS NULL", tenantID, id).First(&document).Error; err != nil {
		return http.StatusNotFound, nil, "文档不存在"
	}
	if expected > 0 && (document.EffectiveVersion != expected || document.CurrentVersion != expected) {
		return 409, nil, "文档已变化，请重新分类"
	}
	if job != "" {
		result := decodeRoute(document.Routing)
		cfg := h.routingSettings(c)
		if expected <= 0 || !libraryEditor(c) || result.Job != job || cfg.Mode == "" || cfg.Mode == "manual" {
			return 409, nil, "分类建议已变化，请刷新"
		}
		if automatic {
			if cfg.Mode != "auto" || result.State != "running" || (kbID != cfg.AdvisorID && kbID != cfg.MediaID) {
				return 409, nil, "自动关联已关闭"
			}
		} else if (result.State != "ready" && result.State != "link_failed") || !slices.Contains(result.targets(cfg), kbID) {
			return 409, nil, "请重新核对推荐知识库"
		}
	}
	if document.EffectiveVersion == 0 {
		return 409, nil, "暂无可用版本，请检查正文解析结果"
	}
	authorize := h.linkWriteContext
	if automatic && job != "" {
		authorize = h.managedLibraryWrite
	}
	writeCtx, err := authorize(c, kbID)
	if sharedLibrary(c) != nil && err != nil {
		return 403, nil, "无权修改该知识库"
	}
	if errors.Is(err, access.ErrNotFound) {
		return http.StatusNotFound, nil, "知识库不存在"
	}
	if err != nil {
		return http.StatusForbidden, nil, "无权修改该知识库"
	}
	var existing types.DocumentLibraryLink
	if err := h.db.WithContext(c.Request.Context()).Where("tenant_id = ? AND document_id = ? AND knowledge_base_id = ?",
		tenantID, document.ID, kbID).First(&existing).Error; err == nil {
		return 200, &existing, ""
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return http.StatusInternalServerError, nil, "知识库关联读取失败"
	}
	var version types.DocumentLibraryVersion
	if err := h.db.WithContext(c.Request.Context()).Where("tenant_id = ? AND document_id = ? AND version = ?",
		tenantID, document.ID, document.EffectiveVersion).Where("parse_status = ?", "ready").First(&version).Error; err != nil {
		return http.StatusNotFound, nil, "当前文档版本不存在"
	}
	body, err := h.readStoredObject(c, tenantID, version.ObjectPath)
	if err != nil {
		return http.StatusBadGateway, nil, "无法读取文档原件"
	}
	copyName, body, err := knowledgeWordCopy(c.Request.Context(), version.FileName, body)
	if err != nil {
		return http.StatusBadGateway, nil, err.Error()
	}
	fileHeader, cleanup, err := multipartHeader(copyName, body)
	if err != nil {
		return http.StatusInternalServerError, nil, "文档无法交给解析流程"
	}
	defer cleanup()
	metadata := map[string]string{"document_library_id": document.ID, "document_library_version": fmt.Sprint(version.Version)}
	if err := recheckLibrary(c, h.db.WithContext(c.Request.Context()), types.OrgRoleEditor); err != nil {
		return 403, nil, errLibraryRevoked.Error()
	}
	if sharedLibrary(c) != nil && !automatic {
		if writeCtx, err = authorize(c, kbID); err != nil {
			return 403, nil, "无权修改该知识库"
		}
	}
	knowledge, createErr := h.knowledgeService.CreateKnowledgeFromFile(writeCtx, kbID, fileHeader,
		metadata, nil, copyName, nil, "document_library", nil)
	var duplicate *types.DuplicateKnowledgeError
	// A recommendation must not adopt a pre-existing, unrelated KB file:
	// future versions would replace an original outside this library.
	if errors.As(createErr, &duplicate) {
		return 409, nil, "目标库存在重复文档，请人工核对"
	}
	if createErr != nil {
		if sharedLibrary(c) != nil {
			return 400, nil, "关联失败，请检查知识库权限和文档状态"
		}
		return http.StatusBadRequest, nil, createErr.Error()
	}
	if knowledge == nil || knowledge.ID == "" {
		return 502, nil, "未返回知识库副本"
	}
	link := types.DocumentLibraryLink{
		ID: uuid.NewString(), TenantID: tenantID, DocumentID: document.ID, KnowledgeBaseID: kbID,
		KnowledgeID: knowledge.ID, PendingVersion: version.Version, SyncStatus: "processing",
	}
	if knowledge.ParseStatus == types.ParseStatusCompleted {
		link.SyncedVersion = version.Version
		link.PendingVersion = 0
		link.SyncStatus = "synced"
	}
	if err := h.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		if err := recheckLibrary(c, tx, types.OrgRoleEditor); err != nil {
			return err
		}
		// Creating a KB entry may be slow. Recheck the selected version under lock.
		q := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("tenant_id=? AND id=? AND effective_version=? AND recycled_at IS NULL", tenantID, id, version.Version)
		if expected > 0 {
			q = q.Where("current_version=?", expected)
		}
		if job != "" {
			q = q.Where("routing=?", document.Routing)
		}
		var current types.DocumentLibraryDocument
		if err := q.Take(&current).Error; err != nil {
			return err
		}
		if current.BusinessMetadata != "" && current.BusinessMetadata != "{}" {
			if err := writeBusinessFields(tx, link, "{}", current.BusinessMetadata); err != nil {
				return err
			}
		}
		return tx.Create(&link).Error
	}); err != nil {
		// A duplicate refers to existing knowledge, not an upload we can roll back.
		if createErr == nil && knowledge.ID != "" {
			_ = h.knowledgeService.DeleteKnowledge(writeCtx, knowledge.ID)
		}
		return http.StatusInternalServerError, nil, "知识库关联保存失败"
	}
	return 201, &link, ""
}

func (h *DocumentLibraryHandler) syncLinkedKnowledgeBases(c *gin.Context, documentID string, version int, body []byte, fileName string) bool {
	failed := false
	tenantID := documentLibraryTenant(c)
	var links []types.DocumentLibraryLink
	if err := h.db.WithContext(c.Request.Context()).Where("tenant_id = ? AND document_id = ? AND knowledge_id <> ''", tenantID, documentID).Find(&links).Error; err != nil {
		return true
	}
	if len(links) == 0 {
		return false
	}
	var fileHeader *multipart.FileHeader
	var prepareErr error
	for _, link := range links {
		if (link.SyncedVersion == version && link.SyncStatus == "synced") || (link.PendingVersion == version && link.SyncStatus == "processing") {
			continue
		}
		var count int64
		if err := h.db.WithContext(c.Request.Context()).Model(&types.DocumentLibraryDocument{}).Where("id=? AND tenant_id=? AND effective_version=? AND recycled_at IS NULL", documentID, tenantID, version).Count(&count).Error; err != nil || count != 1 {
			return true
		}
		metadata := map[string]string{"document_library_id": documentID, "document_library_version": fmt.Sprint(version)}
		if fileHeader == nil && prepareErr == nil {
			fileName, body, prepareErr = knowledgeWordCopy(c.Request.Context(), fileName, body)
			if prepareErr == nil {
				var cleanup func()
				fileHeader, cleanup, prepareErr = multipartHeader(fileName, body)
				defer cleanup()
			}
		}
		writeCtx, replaceErr := h.managedLibraryWrite(c, link.KnowledgeBaseID)
		if replaceErr == nil {
			replaceErr = prepareErr
		}
		var knowledge *types.Knowledge
		if replaceErr == nil {
			var owned types.Knowledge
			replaceErr = h.db.WithContext(writeCtx).Select("id,metadata").Where("tenant_id=? AND knowledge_base_id=? AND id=?", tenantID, link.KnowledgeBaseID, link.KnowledgeID).First(&owned).Error
			if replaceErr == nil && owned.GetMetadata()["document_library_id"] != documentID {
				replaceErr = errors.New("该副本不属于当前文档，请人工核对")
			}
		}
		if replaceErr == nil {
			knowledge, replaceErr = h.knowledgeService.ReplaceKnowledgeFile(writeCtx, link.KnowledgeID, fileHeader, fileName, metadata)
			// A previous attempt may have installed the bytes but failed parsing.
			// An identical-file response does not enqueue a second parse on its own.
			if knowledge != nil && knowledge.ID == link.KnowledgeID && errors.As(replaceErr, new(*types.DuplicateKnowledgeError)) &&
				(knowledge.ParseStatus == types.ParseStatusFailed || knowledge.ParseStatus == types.ParseStatusCancelled) {
				knowledge, replaceErr = h.knowledgeService.ReparseKnowledge(writeCtx, link.KnowledgeID, nil)
			}
		}
		status := "processing"
		pendingVersion := version
		syncedVersion := link.SyncedVersion
		lastError := ""
		if replaceErr == nil && (knowledge == nil || knowledge.ID != link.KnowledgeID) {
			replaceErr = errors.New("同步未返回原关联文档")
		}
		if replaceErr != nil && (knowledge == nil || knowledge.ID != link.KnowledgeID || !errors.As(replaceErr, new(*types.DuplicateKnowledgeError))) {
			failed = true
			status = "failed"
			pendingVersion = 0
			lastError = replaceErr.Error()
		} else if knowledge != nil && knowledge.ParseStatus == types.ParseStatusCompleted {
			status = "synced"
			syncedVersion = version
			pendingVersion = 0
		}
		result := h.db.WithContext(c.Request.Context()).Model(&types.DocumentLibraryLink{}).
			Where("tenant_id = ? AND id = ? AND knowledge_id=? AND EXISTS (SELECT 1 FROM document_library_documents d WHERE d.id=? AND d.tenant_id=? AND d.effective_version=?)", tenantID, link.ID, link.KnowledgeID, documentID, tenantID, version).
			Updates(map[string]any{"sync_status": status, "pending_version": pendingVersion,
				"synced_version": syncedVersion, "last_error": lastError, "updated_at": time.Now()})
		if result.Error != nil || result.RowsAffected != 1 {
			failed = true
		}
	}
	return failed
}

func (h *DocumentLibraryHandler) readStoredObject(c *gin.Context, tenantID uint64, objectPath string) ([]byte, error) {
	if objectPath == "" {
		return nil, fmt.Errorf("stored object path is empty")
	}
	storage, err := documentLibraryFileService(c, tenantID, objectPath, h.fileService, h.tenantService, h.storageResolver)
	if err != nil {
		return nil, err
	}
	reader, err := storage.GetFile(c.Request.Context(), objectPath)
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	return io.ReadAll(io.LimitReader(reader, maxDocumentLibraryUploadSize+1))
}

func multipartHeader(fileName string, body []byte) (*multipart.FileHeader, func(), error) {
	var requestBody bytes.Buffer
	writer := multipart.NewWriter(&requestBody)
	part, err := writer.CreateFormFile("file", filepath.Base(fileName))
	if err != nil {
		return nil, func() {}, err
	}
	if _, err := part.Write(body); err != nil {
		return nil, func() {}, err
	}
	if err := writer.Close(); err != nil {
		return nil, func() {}, err
	}
	request := httptest.NewRequest(http.MethodPost, "/", &requestBody)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	if err := request.ParseMultipartForm(32 << 20); err != nil {
		return nil, func() {}, err
	}
	files := request.MultipartForm.File["file"]
	if len(files) == 0 {
		request.MultipartForm.RemoveAll()
		return nil, func() {}, fmt.Errorf("multipart file missing")
	}
	return files[0], func() { _ = request.MultipartForm.RemoveAll() }, nil
}

func (h *DocumentLibraryHandler) Versions(c *gin.Context) {
	tenantID := documentLibraryTenant(c)
	var document types.DocumentLibraryDocument
	if err := h.db.WithContext(c.Request.Context()).Where("tenant_id = ? AND id = ? AND recycled_at IS NULL", tenantID, c.Param("id")).First(&document).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "文档不存在"})
		return
	}
	var versions []types.DocumentLibraryVersion
	q := h.db.WithContext(c.Request.Context()).Where("tenant_id = ? AND document_id = ?", tenantID, document.ID)
	if libraryViewer(c) {
		if document.EffectiveVersion < 1 {
			revisionError(c, 404, "文档不存在")
			return
		}
		document.CurrentVersion = document.EffectiveVersion
		q = q.Where("version<=? AND (effective_at IS NOT NULL OR version=?) AND approval_status<>'review' AND parse_status='ready'", document.EffectiveVersion, document.EffectiveVersion)
	}
	if err := q.Order("version DESC").Find(&versions).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "版本记录读取失败"})
		return
	}
	for i := range versions {
		if versions[i].EffectiveAt != nil {
			versions[i].ReviewNote = ""
		}
		if libraryViewer(c) {
			versions[i].ReviewNote = ""
			versions[i].FileHash = ""
			versions[i].ContentHash = ""
		}
		versions[i].ObjectPath = ""
		versions[i].SearchTextPath = ""
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": versions, "effective_version": document.EffectiveVersion, "current_version": document.CurrentVersion})
}

func (h *DocumentLibraryHandler) UpdateTags(c *gin.Context) {
	tenantID := documentLibraryTenant(c)
	var request struct {
		Tags []string `json:"tags"`
	}
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "标签格式不正确"})
		return
	}
	if len(request.Tags) > 50 {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "每份文档最多添加 50 个标签"})
		return
	}
	seen := make(map[string]struct{}, len(request.Tags))
	tags := make([]string, 0, len(request.Tags))
	for _, raw := range request.Tags {
		tag := strings.TrimSpace(raw)
		if tag == "" || len([]rune(tag)) > 64 {
			continue
		}
		key := strings.ToLower(tag)
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		tags = append(tags, tag)
	}
	encoded, err := json.Marshal(tags)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "标签保存失败"})
		return
	}
	result := h.db.WithContext(c.Request.Context()).Model(&types.DocumentLibraryDocument{}).
		Where("tenant_id = ? AND id = ? AND recycled_at IS NULL", tenantID, c.Param("id")).
		Updates(map[string]any{"tags": string(encoded), "updated_at": time.Now()})
	if result.Error != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "标签保存失败"})
		return
	}
	if result.RowsAffected == 0 {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "文档不存在"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{"tags": tags}})
}

// Restore creates a new latest version whose bytes and extracted text match a
// historical version. This keeps the event visible in the version timeline.
func (h *DocumentLibraryHandler) Restore(c *gin.Context) {
	tenantID := documentLibraryTenant(c)
	var document types.DocumentLibraryDocument
	if err := h.db.WithContext(c.Request.Context()).Where("tenant_id = ? AND id = ? AND recycled_at IS NULL", tenantID, c.Param("id")).First(&document).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "文档不存在"})
		return
	}
	var source types.DocumentLibraryVersion
	if err := h.db.WithContext(c.Request.Context()).Where("tenant_id = ? AND document_id = ? AND version = ?",
		tenantID, document.ID, c.Param("version")).First(&source).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "历史版本不存在"})
		return
	}
	approve := strings.HasSuffix(c.FullPath(), "/approve")
	if source.ActivationMode == "review" && (source.Version != document.CurrentVersion || !libraryApprover(c) || sharedLibrary(c) != nil && !approve) {
		revisionError(c, 403, "冲突版本须由管理员核对后发布")
		return
	}
	if approve && (source.ActivationMode != "review" || source.EffectiveAt != nil) {
		revisionError(c, 409, "该版本已处理，请刷新")
		return
	}
	if sharedLibrary(c) != nil && !approve && (source.EffectiveAt == nil && source.Version != document.EffectiveVersion || source.Version == document.CurrentVersion || c.Query("base_version") != strconv.Itoa(document.CurrentVersion)) {
		revisionError(c, 409, "请选择已生效的历史版本并刷新后再试")
		return
	}
	if source.ParseStatus != "ready" {
		revisionError(c, 409, "该版本未成功解析，无法恢复")
		return
	}
	body, readErr := h.readStoredObject(c, tenantID, source.ObjectPath)
	if readErr != nil || len(body) == 0 || (source.FileHash != "" && libraryHash(body) != source.FileHash) {
		revisionError(c, 502, "无法校验原件，未恢复历史版本")
		return
	}
	if approve {
		h.approveVersion(c, document, source, body)
		return
	}
	storage, err := documentLibraryFileService(c, tenantID, source.ObjectPath, h.fileService, h.tenantService, h.storageResolver)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"success": false, "message": "无法连接文档存储"})
		return
	}
	// Releasing a previously published file is still a new publication.
	// Its terms may now conflict with the current effective version.
	var activation types.DocumentLibraryVersion
	if source.ActivationMode == "review" {
		// Older local clients approved the current held version via /restore.
		// The admin check above is mandatory and shared users use /approve.
		now := time.Now().UTC()
		activation.EffectiveAt = &now
	} else {
		text, err := h.readStoredObject(c, tenantID, source.SearchTextPath)
		if err != nil || len(text) == 0 || (source.ContentHash != "" && libraryContentHash(string(text)) != source.ContentHash) {
			revisionError(c, 409, "历史版本正文无法校验，未恢复")
			return
		}
		h.prepareParsedVersion(c, &activation, string(text))
	}
	nextVersion := document.CurrentVersion + 1
	libraryAuditTarget(c, document.ID, nextVersion)
	// The catalog stores the copy owner in resource_bindings.owner_id (64 characters).
	versionID := uuid.NewString()
	objectPath, err := storage.CopyFile(c.Request.Context(), source.ObjectPath, tenantID, versionID)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"success": false, "message": "历史版本恢复失败"})
		return
	}
	userID, _ := c.Get(types.UserIDContextKey.String())
	createdBy, _ := userID.(string)
	restored := types.DocumentLibraryVersion{
		EffectiveAt: activation.EffectiveAt, ActivationMode: activation.ActivationMode, ReviewNote: activation.ReviewNote,
		ID: versionID, DocumentID: document.ID, TenantID: tenantID, Version: nextVersion,
		FileName: source.FileName, FileType: source.FileType, FileSize: source.FileSize,
		FileHash: source.FileHash, ContentHash: source.ContentHash, ObjectPath: objectPath, SearchTextPath: source.SearchTextPath,
		ParseStatus: source.ParseStatus, CreatedBy: createdBy,
	}
	err = h.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		if err := recheckLibrary(c, tx, types.OrgRoleEditor); err != nil {
			return err
		}
		var current types.DocumentLibraryDocument
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("tenant_id=? AND id=? AND current_version=? AND revision=? AND recycled_at IS NULL", tenantID, document.ID, document.CurrentVersion, document.Revision).Take(&current).Error; err != nil {
			return err
		}
		if err := tx.Create(&restored).Error; err != nil {
			return err
		}
		if err := advanceLibraryVersion(tx, &document, &restored, document.Title); err != nil {
			return err
		}
		var terms []types.DocumentLibraryTerm
		if err := tx.Where("tenant_id = ? AND document_id = ? AND version = ?", tenantID, document.ID, source.Version).
			Find(&terms).Error; err != nil {
			return err
		}
		for i := range terms {
			terms[i].Version = nextVersion
		}
		if len(terms) > 0 {
			return tx.CreateInBatches(&terms, 200).Error
		}
		return nil
	})
	if err != nil {
		_ = storage.DeleteFile(c.Request.Context(), objectPath)
		if errors.Is(err, errLibraryRevoked) {
			revisionError(c, 403, err.Error())
			return
		}
		if errors.Is(err, gorm.ErrRecordNotFound) {
			revisionError(c, 409, "文档已变化，请刷新后重试")
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "历史版本记录保存失败"})
		return
	}
	syncFailed := restored.EffectiveAt != nil && h.syncLinkedKnowledgeBases(c, document.ID, nextVersion, body, restored.FileName)
	h.routeUpload(c, restored, false)
	restored.ObjectPath = ""
	restored.SearchTextPath = ""
	c.JSON(http.StatusCreated, gin.H{"success": true, "data": restored, "sync_failed": syncFailed})
}

func (h *DocumentLibraryHandler) DownloadVersion(c *gin.Context) {
	tenantID := documentLibraryTenant(c)
	var version types.DocumentLibraryVersion
	if err := h.db.WithContext(c.Request.Context()).Where("tenant_id = ? AND document_id = ? AND version = ?",
		tenantID, c.Param("id"), c.Param("version")).Where("EXISTS (SELECT 1 FROM document_library_documents d WHERE d.id=document_library_versions.document_id AND d.tenant_id=document_library_versions.tenant_id AND d.recycled_at IS NULL)").First(&version).Error; err != nil {
		c.Status(http.StatusNotFound)
		return
	}
	storage, err := documentLibraryFileService(c, tenantID, version.ObjectPath, h.fileService, h.tenantService, h.storageResolver)
	if err != nil {
		c.Status(http.StatusBadGateway)
		return
	}
	reader, err := storage.GetFile(c.Request.Context(), version.ObjectPath)
	if err != nil {
		c.Status(http.StatusNotFound)
		return
	}
	defer reader.Close()
	c.Header("Content-Disposition", fmt.Sprintf("attachment; filename*=UTF-8''%s", url.PathEscape(version.FileName)))
	c.Header("Content-Type", "application/octet-stream")
	_, _ = io.Copy(c.Writer, reader)
}

func (h *DocumentLibraryHandler) readDocument(c *gin.Context, fileName string, body []byte) (string, error) {
	ctx := c.Request.Context()
	if strings.EqualFold(filepath.Ext(fileName), ".docx") && binaryWordDocument(body) {
		fileName = wordCopyName(fileName)
	}
	fileType := strings.TrimPrefix(strings.ToLower(filepath.Ext(fileName)), ".")
	reader, err := docparser.NewReader(ctx, "", fileType, false, docparser.ReaderDeps{Remote: h.documentReader})
	if err != nil {
		return "", err
	}
	result, err := reader.Read(ctx, &types.ReadRequest{
		FileContent: body, FileName: fileName, FileType: fileType,
	})
	if err != nil {
		return "", err
	}
	if result == nil {
		return "", fmt.Errorf("document parser returned no result")
	}
	return result.MarkdownContent, nil
}

func documentLibraryTerms(content string) []string {
	runes := []rune(strings.ToLower(content))
	seen := make(map[string]struct{})
	const limit = 25000
	terms := make([]string, 0, min(limit, len(runes)))
	latin := strings.Builder{}
	flushLatin := func() {
		term := latin.String()
		latin.Reset()
		if n := len([]rune(term)); n >= 2 && n <= 128 {
			if _, exists := seen[term]; !exists {
				seen[term] = struct{}{}
				terms = append(terms, term)
			}
		}
	}
	for index, current := range runes {
		if len(terms) >= limit {
			break
		}
		if unicode.IsLetter(current) || unicode.IsDigit(current) {
			if current > unicode.MaxASCII {
				flushLatin()
				if index+1 < len(runes) && (unicode.IsLetter(runes[index+1]) || unicode.IsDigit(runes[index+1])) {
					term := string([]rune{current, runes[index+1]})
					if _, exists := seen[term]; !exists {
						seen[term] = struct{}{}
						terms = append(terms, term)
					}
				}
			} else {
				latin.WriteRune(current)
			}
		} else {
			flushLatin()
		}
	}
	flushLatin()
	if len(terms) > limit {
		terms = terms[:limit]
	}
	return terms
}

func excerpt(content string, maxRunes int) string {
	content = strings.TrimSpace(content)
	runes := []rune(content)
	if len(runes) <= maxRunes {
		return content
	}
	return string(runes[:maxRunes]) + "…"
}

func (h *DocumentLibraryHandler) prepareParsedVersion(c *gin.Context, version *types.DocumentLibraryVersion, parsed string) {
	if len(businessRules(parsed)) > 0 {
		matches, err := h.ruleCandidates(c, documentLibraryTerms(parsed), parsed, true)
		if err != nil {
			version.ReviewNote = "无法核对关联条款，请人工复核"
		} else if len(matches) > 0 {
			m := matches[0]
			version.ReviewNote = fmt.Sprintf("%s V%d · %s", m.Title, m.Version, m.Reason)
		}
		if version.ReviewNote != "" {
			version.ActivationMode = "review"
		}
	}
	if version.ReviewNote == "" {
		now := time.Now().UTC()
		version.EffectiveAt = &now
	}
}
func indexLibraryText(tx *gorm.DB, v types.DocumentLibraryVersion, parsed string) error {
	tenantID, versionNumber := v.TenantID, v.Version
	indexedTerms := documentLibraryTerms(parsed)
	if len(indexedTerms) > 0 {
		terms := make([]types.DocumentLibraryTerm, 0)
		for _, term := range indexedTerms {
			terms = append(terms, types.DocumentLibraryTerm{TenantID: tenantID, DocumentID: v.DocumentID, Version: versionNumber, Term: term})
		}
		if err := tx.CreateInBatches(&terms, 200).Error; err != nil {
			return err
		}
	}
	return nil
}

// ReparseDocument only repairs the current failed version. Never replace the source or append a revision.
func (h *DocumentLibraryHandler) ReparseDocument(c *gin.Context) {
	if !libraryEditor(c) {
		revisionError(c, 403, "没有重新解析权限")
		return
	}
	tenant := documentLibraryTenant(c)
	n, err := strconv.Atoi(c.Param("version"))
	ctx := c.Request.Context()
	db := h.db.WithContext(ctx)
	var v types.DocumentLibraryVersion
	if err != nil || n < 1 || libraryVersions(db, tenant).Select("v.*").Where("v.document_id=? AND v.version=? AND d.current_version=v.version AND v.parse_status='parse_failed'", c.Param("id"), n).Take(&v).Error != nil {
		revisionError(c, 409, "仅可重试当前解析失败的版本")
		return
	}
	body, err := h.readStoredObject(c, tenant, v.ObjectPath)
	if err != nil || len(body) > maxDocumentLibraryUploadSize || libraryHash(body) != v.FileHash {
		revisionError(c, 409, "原件读取或校验失败")
		return
	}
	parsed, err := h.readDocument(c, v.FileName, body)
	if err != nil {
		revisionError(c, 502, "解析服务读取失败，请检查大小限制和服务状态")
		return
	}
	if strings.TrimSpace(parsed) == "" {
		revisionError(c, 422, "未提取到正文，请检查原件或使用 OCR")
		return
	}
	storage, err := documentLibraryFileService(c, tenant, "", h.fileService, h.tenantService, h.storageResolver)
	if err != nil {
		revisionError(c, 502, "无法连接文档存储")
		return
	}
	v.SearchTextPath, err = storage.SaveBytes(ctx, []byte(parsed), tenant, fmt.Sprintf("doclib-%s-v%d-search.txt", uuid.NewString(), n), false)
	if err != nil {
		revisionError(c, 502, "文档检索文本保存失败")
		return
	}
	v.ParseStatus = "ready"
	v.ContentHash = libraryContentHash(parsed)
	h.prepareParsedVersion(c, &v, parsed)
	err = db.Transaction(func(tx *gorm.DB) error {
		if err := recheckLibrary(c, tx, types.OrgRoleEditor); err != nil {
			return err
		}
		updates := map[string]any{"updated_at": time.Now().UTC(), "routing": "", "revision": gorm.Expr("revision+1")}
		if v.EffectiveAt != nil {
			updates["effective_version"] = n
		}
		if tx.Model(&types.DocumentLibraryDocument{}).Where("tenant_id=? AND id=? AND current_version=? AND recycled_at IS NULL", tenant, v.DocumentID, n).Updates(updates).RowsAffected != 1 {
			return gorm.ErrRecordNotFound
		}
		if tx.Model(&v).Where("tenant_id=? AND parse_status='parse_failed'", tenant).Select("SearchTextPath", "ContentHash", "ParseStatus", "ReviewNote", "ActivationMode", "EffectiveAt").Updates(&v).RowsAffected != 1 {
			return gorm.ErrRecordNotFound
		}
		if err := tx.Where("tenant_id=? AND document_id=? AND version=?", tenant, v.DocumentID, n).Delete(&types.DocumentLibraryTerm{}).Error; err != nil {
			return err
		}
		return indexLibraryText(tx, v, parsed)
	})
	if err != nil {
		_ = storage.DeleteFile(context.WithoutCancel(ctx), v.SearchTextPath)
		if errors.Is(err, errLibraryRevoked) {
			revisionError(c, 403, err.Error())
			return
		}
		revisionError(c, 409, "解析结果未保存，请刷新后检查版本")
		return
	}
	if n > 1 && v.EffectiveAt != nil {
		h.syncLinkedKnowledgeBases(c, v.DocumentID, n, body, v.FileName)
	}
	h.routeUpload(c, v, n == 1)
	c.JSON(200, gin.H{"success": true, "review": v.ReviewNote != ""})
}
