package handler

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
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
	cfg              *config.Config
	db               *gorm.DB
	fileService      interfaces.FileService
	tenantService    interfaces.TenantService
	storageResolver  interfaces.StorageBackendResolver
	documentReader   interfaces.DocumentReader
	kbService        interfaces.KnowledgeBaseService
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
	knowledgeService interfaces.KnowledgeService,
) *DocumentLibraryHandler {
	return &DocumentLibraryHandler{
		cfg: cfg, db: db, fileService: fileService, tenantService: tenantService,
		storageResolver: storageResolver, documentReader: documentReader,
		kbService: kbService, knowledgeService: knowledgeService,
	}
}

type documentLibraryCandidate struct {
	DocumentID    string `json:"document_id"`
	Title         string `json:"title"`
	Version       int    `json:"version"`
	FileName      string `json:"file_name"`
	MatchedTerms  int    `json:"matched_terms"`
	MatchPercent  int    `json:"match_percent"`
	ExtractedText string `json:"excerpt,omitempty"`
}

func documentLibraryTenant(c *gin.Context) uint64 {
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
	dbQuery := h.db.WithContext(c.Request.Context()).Table("document_library_documents AS d").
		Select("d.id, d.tenant_id, d.title, d.current_version, d.tags, d.created_by, d.created_at, d.updated_at, v.file_name, v.file_type, v.file_size, v.file_hash, v.parse_status, v.created_at AS version_created_at").
		Joins("LEFT JOIN document_library_versions AS v ON v.document_id = d.id AND v.version = d.current_version").
		Where("d.tenant_id = ?", tenantID)
	if query != "" {
		like := "%" + strings.ReplaceAll(strings.ReplaceAll(query, "%", "\\%"), "_", "\\_") + "%"
		dbQuery = dbQuery.Where("d.title LIKE ? OR v.file_name LIKE ? OR CAST(d.tags AS TEXT) LIKE ?", like, like, like)
	}
	var rows []map[string]any
	if err := dbQuery.Order("d.updated_at DESC").Limit(500).Find(&rows).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "文档列表读取失败"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": rows})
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
	parsed, _ := h.readDocument(c, header.Filename, body)
	terms := documentLibraryTerms(parsed)
	if len(terms) == 0 {
		c.JSON(http.StatusOK, gin.H{"success": true, "data": []documentLibraryCandidate{}, "possible_conflicts": []documentRuleConflict{}})
		return
	}
	type matchRow struct {
		DocumentID   string
		Title        string
		Version      int
		FileName     string
		MatchedTerms int
	}
	var rows []matchRow
	tenantID := documentLibraryTenant(c)
	query := h.db.WithContext(c.Request.Context()).Table("document_library_terms AS t").
		Select("d.id AS document_id, d.title, d.current_version AS version, v.file_name, COUNT(DISTINCT t.term) AS matched_terms").
		Joins("JOIN document_library_documents AS d ON d.id = t.document_id AND d.tenant_id = t.tenant_id").
		Joins("JOIN document_library_versions AS v ON v.document_id = d.id AND v.version = d.current_version").
		Where("t.tenant_id = ? AND t.version = d.current_version AND t.term IN ?", tenantID, terms).
		Group("d.id, d.title, d.current_version, v.file_name").
		Order("matched_terms DESC").Limit(20)
	if err := query.Find(&rows).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "候选文档检索失败"})
		return
	}
	results := make([]documentLibraryCandidate, 0, len(rows))
	possibleConflicts := make([]documentRuleConflict, 0)
	for _, row := range rows {
		var version types.DocumentLibraryVersion
		_ = h.db.WithContext(c.Request.Context()).Where("document_id = ? AND version = ?", row.DocumentID, row.Version).
			First(&version).Error
		storedText, _ := h.readStoredObject(c, tenantID, version.SearchTextPath)
		previousText := string(storedText)
		results = append(results, documentLibraryCandidate{
			DocumentID: row.DocumentID, Title: row.Title, Version: row.Version,
			FileName: row.FileName, MatchedTerms: row.MatchedTerms,
			MatchPercent:  min(100, row.MatchedTerms*100/max(1, len(terms))),
			ExtractedText: excerpt(previousText, 260),
		})
		possibleConflicts = append(possibleConflicts,
			compareDocumentRules(row.DocumentID, row.Title, row.Version, row.FileName, previousText, parsed)...)
		if len(possibleConflicts) > 20 {
			possibleConflicts = possibleConflicts[:20]
		}
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": results, "possible_conflicts": possibleConflicts})
}

// PossibleConflicts finds clauses on related topics with different numeric
// values. It reports evidence for review and never labels a match definitive.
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
	type matchRow struct {
		DocumentID string
		Title      string
		Version    int
		FileName   string
	}
	var candidates []matchRow
	tenantID := documentLibraryTenant(c)
	err = h.db.WithContext(c.Request.Context()).Table("document_library_terms AS t").
		Select("d.id AS document_id, d.title, d.current_version AS version, v.file_name").
		Joins("JOIN document_library_documents AS d ON d.id = t.document_id AND d.tenant_id = t.tenant_id").
		Joins("JOIN document_library_versions AS v ON v.document_id = d.id AND v.version = d.current_version").
		Where("t.tenant_id = ? AND t.version = d.current_version AND t.term IN ?", tenantID, terms).
		Group("d.id, d.title, d.current_version, v.file_name").
		Order("COUNT(DISTINCT t.term) DESC").Limit(20).Find(&candidates).Error
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "规定比对失败"})
		return
	}
	var results []documentRuleConflict
	for _, candidate := range candidates {
		var version types.DocumentLibraryVersion
		if err := h.db.WithContext(c.Request.Context()).
			Where("document_id = ? AND version = ?", candidate.DocumentID, candidate.Version).First(&version).Error; err != nil {
			continue
		}
		storedText, err := h.readStoredObject(c, tenantID, version.SearchTextPath)
		if err != nil {
			continue
		}
		results = append(results, compareDocumentRules(candidate.DocumentID, candidate.Title,
			candidate.Version, candidate.FileName, string(storedText), content)...)
		if len(results) >= 20 {
			break
		}
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": results})
}

func numericRuleLines(content string) []string {
	var lines []string
	for _, raw := range strings.Split(content, "\n") {
		line := strings.TrimSpace(raw)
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
					Reason: "相关条款的数值不同，请核对适用范围和生效时间",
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
	file, header, err := c.Request.FormFile("file")
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "请选择要上传的文件"})
		return
	}
	defer file.Close()
	if header.Size <= 0 || header.Size > maxDocumentLibraryUploadSize {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "文件大小必须大于 0 且不能超过 100 MB"})
		return
	}
	body, err := io.ReadAll(io.LimitReader(file, maxDocumentLibraryUploadSize+1))
	if err != nil || len(body) == 0 || len(body) > maxDocumentLibraryUploadSize {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "文件读取失败或文件过大"})
		return
	}
	tenantID := documentLibraryTenant(c)
	documentID := strings.TrimSpace(c.PostForm("document_id"))
	pathDocumentID := strings.TrimSpace(c.Param("id"))
	if pathDocumentID != "" && documentID != "" && documentID != pathDocumentID {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "文档版本路径和请求内容不一致"})
		return
	}
	if pathDocumentID != "" {
		documentID = pathDocumentID
	}
	title := strings.TrimSpace(c.PostForm("title"))
	if title == "" {
		title = strings.TrimSuffix(filepath.Base(header.Filename), filepath.Ext(header.Filename))
	}
	var document types.DocumentLibraryDocument
	if documentID != "" {
		if err := h.db.WithContext(c.Request.Context()).Where("tenant_id = ? AND id = ?", tenantID, documentID).First(&document).Error; err != nil {
			c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "文档不存在"})
			return
		}
		if strings.TrimSpace(c.PostForm("title")) == "" {
			title = document.Title
		}
	} else {
		document = types.DocumentLibraryDocument{ID: uuid.NewString(), TenantID: tenantID, Title: title, Tags: "[]"}
	}
	parsed, parseErr := h.readDocument(c, header.Filename, body)
	fileSum := sha256.Sum256(body)
	versionNumber := document.CurrentVersion + 1
	storage, err := documentLibraryFileService(c, tenantID, "", h.fileService, h.tenantService, h.storageResolver)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "无法连接文档存储"})
		return
	}
	storageName := fmt.Sprintf("doclib-%s-v%d-%s", document.ID, versionNumber, filepath.Base(header.Filename))
	objectPath, err := storage.SaveBytes(c.Request.Context(), body, tenantID, storageName, false)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"success": false, "message": "文件写入对象存储失败"})
		return
	}
	searchTextPath := ""
	if strings.TrimSpace(parsed) != "" {
		searchTextPath, err = storage.SaveBytes(c.Request.Context(), []byte(parsed), tenantID,
			fmt.Sprintf("doclib-%s-v%d-search.txt", document.ID, versionNumber), false)
		if err != nil {
			_ = storage.DeleteFile(c.Request.Context(), objectPath)
			c.JSON(http.StatusBadGateway, gin.H{"success": false, "message": "文档检索文本保存失败"})
			return
		}
	}
	userID, _ := c.Get(types.UserIDContextKey.String())
	createdBy, _ := userID.(string)
	parseStatus := "ready"
	if parseErr != nil || strings.TrimSpace(parsed) == "" {
		parseStatus = "parse_failed"
	}
	version := types.DocumentLibraryVersion{
		ID: uuid.NewString(), DocumentID: document.ID, TenantID: tenantID, Version: versionNumber,
		FileName: filepath.Base(header.Filename), FileType: strings.TrimPrefix(strings.ToLower(filepath.Ext(header.Filename)), "."),
		FileSize: int64(len(body)), FileHash: hex.EncodeToString(fileSum[:]), ObjectPath: objectPath,
		SearchTextPath: searchTextPath, ParseStatus: parseStatus, CreatedBy: createdBy,
	}
	txErr := h.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		if document.CurrentVersion == 0 {
			document.CreatedBy = createdBy
			if err := tx.Create(&document).Error; err != nil {
				return err
			}
		}
		if err := tx.Create(&version).Error; err != nil {
			return err
		}
		if err := tx.Model(&document).Updates(map[string]any{"title": title, "current_version": versionNumber, "updated_at": time.Now()}).Error; err != nil {
			return err
		}
		indexedTerms := documentLibraryTerms(parsed)
		if len(indexedTerms) > 0 {
			terms := make([]types.DocumentLibraryTerm, 0)
			for _, term := range indexedTerms {
				terms = append(terms, types.DocumentLibraryTerm{TenantID: tenantID, DocumentID: document.ID, Version: versionNumber, Term: term})
			}
			if err := tx.Create(&terms).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if txErr != nil {
		_ = storage.DeleteFile(c.Request.Context(), objectPath)
		if searchTextPath != "" {
			_ = storage.DeleteFile(c.Request.Context(), searchTextPath)
		}
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "文档版本记录保存失败"})
		return
	}
	document.Title = title
	document.CurrentVersion = versionNumber
	document.UpdatedAt = time.Now()
	h.syncLinkedKnowledgeBases(c, document.ID, versionNumber, body, version.FileName)
	version.ObjectPath = ""
	version.SearchTextPath = ""
	c.JSON(http.StatusCreated, gin.H{"success": true, "data": gin.H{"document": document, "version": version}})
}

func (h *DocumentLibraryHandler) ListLinks(c *gin.Context) {
	tenantID := documentLibraryTenant(c)
	var document types.DocumentLibraryDocument
	if err := h.db.WithContext(c.Request.Context()).Where("tenant_id = ? AND id = ?", tenantID, c.Param("id")).First(&document).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "文档不存在"})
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
	for _, link := range links {
		var kb types.KnowledgeBase
		_ = h.db.WithContext(c.Request.Context()).Select("id, name").Where("id = ?", link.KnowledgeBaseID).First(&kb).Error
		views = append(views, linkView{DocumentLibraryLink: link, KnowledgeBaseName: kb.Name})
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": views})
}

func (h *DocumentLibraryHandler) refreshDocumentLibraryLinks(c *gin.Context, tenantID uint64, links []types.DocumentLibraryLink) {
	for index := range links {
		link := &links[index]
		if link.PendingVersion == 0 || link.KnowledgeID == "" || link.SyncStatus == "failed" {
			continue
		}
		var knowledge types.Knowledge
		if err := h.db.WithContext(c.Request.Context()).Select("id, parse_status, error_message").
			Where("tenant_id = ? AND id = ?", tenantID, link.KnowledgeID).First(&knowledge).Error; err != nil {
			continue
		}
		updates := map[string]any{}
		if knowledge.ParseStatus == types.ParseStatusCompleted {
			link.SyncedVersion = link.PendingVersion
			link.PendingVersion = 0
			link.SyncStatus = "synced"
			link.LastError = ""
			updates["synced_version"] = link.SyncedVersion
			updates["pending_version"] = 0
			updates["sync_status"] = "synced"
			updates["last_error"] = ""
		} else if knowledge.ParseStatus == types.ParseStatusFailed {
			link.SyncStatus = "failed"
			link.LastError = knowledge.ErrorMessage
			updates["sync_status"] = "failed"
			updates["last_error"] = knowledge.ErrorMessage
		}
		if len(updates) > 0 {
			updates["updated_at"] = time.Now()
			_ = h.db.WithContext(c.Request.Context()).Model(&types.DocumentLibraryLink{}).
				Where("tenant_id = ? AND id = ?", tenantID, link.ID).Updates(updates).Error
		}
	}
}

// Links are supplied in the request body or loaded from storage, so there is
// no :kb_id route guard. Recheck ownership and grant only the current KB for
// each write, including replacements initiated by a later upload or restore.
func (h *DocumentLibraryHandler) linkWriteContext(c *gin.Context, kbID string) (context.Context, error) {
	ctx := c.Request.Context()
	kb, err := h.kbService.GetKnowledgeBaseByID(ctx, kbID)
	if err != nil || kb == nil || kb.ID != kbID || kb.TenantID != documentLibraryTenant(c) {
		return ctx, access.ErrNotFound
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

func (h *DocumentLibraryHandler) AddLink(c *gin.Context) {
	tenantID := documentLibraryTenant(c)
	var request struct {
		KnowledgeBaseID string `json:"knowledge_base_id" binding:"required"`
	}
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "请选择知识库"})
		return
	}
	var document types.DocumentLibraryDocument
	if err := h.db.WithContext(c.Request.Context()).Where("tenant_id = ? AND id = ?", tenantID, c.Param("id")).First(&document).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "文档不存在"})
		return
	}
	writeCtx, err := h.linkWriteContext(c, request.KnowledgeBaseID)
	if errors.Is(err, access.ErrNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "知识库不存在"})
		return
	}
	if err != nil {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "无权修改该知识库"})
		return
	}
	var existing types.DocumentLibraryLink
	if err := h.db.WithContext(c.Request.Context()).Where("tenant_id = ? AND document_id = ? AND knowledge_base_id = ?",
		tenantID, document.ID, request.KnowledgeBaseID).First(&existing).Error; err == nil {
		c.JSON(http.StatusOK, gin.H{"success": true, "data": existing})
		return
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "知识库关联读取失败"})
		return
	}
	var version types.DocumentLibraryVersion
	if err := h.db.WithContext(c.Request.Context()).Where("tenant_id = ? AND document_id = ? AND version = ?",
		tenantID, document.ID, document.CurrentVersion).First(&version).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "当前文档版本不存在"})
		return
	}
	body, err := h.readStoredObject(c, tenantID, version.ObjectPath)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"success": false, "message": "无法读取文档原件"})
		return
	}
	fileHeader, cleanup, err := multipartHeader(version.FileName, body)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "文档无法交给解析流程"})
		return
	}
	defer cleanup()
	metadata := map[string]string{"document_library_id": document.ID, "document_library_version": fmt.Sprint(version.Version)}
	knowledge, createErr := h.knowledgeService.CreateKnowledgeFromFile(writeCtx, request.KnowledgeBaseID, fileHeader,
		metadata, nil, version.FileName, nil, "document_library", nil)
	var duplicate *types.DuplicateKnowledgeError
	if createErr != nil && (knowledge == nil || knowledge.ID == "" || !errors.As(createErr, &duplicate)) {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": createErr.Error()})
		return
	}
	link := types.DocumentLibraryLink{
		ID: uuid.NewString(), TenantID: tenantID, DocumentID: document.ID, KnowledgeBaseID: request.KnowledgeBaseID,
		KnowledgeID: knowledge.ID, PendingVersion: version.Version, SyncStatus: "processing",
	}
	if knowledge.ParseStatus == types.ParseStatusCompleted {
		link.SyncedVersion = version.Version
		link.PendingVersion = 0
		link.SyncStatus = "synced"
	}
	if err := h.db.WithContext(c.Request.Context()).Create(&link).Error; err != nil {
		// A duplicate refers to existing knowledge, not an upload we can roll back.
		if createErr == nil && knowledge.ID != "" {
			_ = h.knowledgeService.DeleteKnowledge(writeCtx, knowledge.ID)
		}
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "知识库关联保存失败"})
		return
	}
	c.JSON(http.StatusCreated, gin.H{"success": true, "data": link})
}

func (h *DocumentLibraryHandler) syncLinkedKnowledgeBases(c *gin.Context, documentID string, version int, body []byte, fileName string) {
	tenantID := documentLibraryTenant(c)
	var links []types.DocumentLibraryLink
	if err := h.db.WithContext(c.Request.Context()).Where("tenant_id = ? AND document_id = ? AND knowledge_id <> ''", tenantID, documentID).Find(&links).Error; err != nil {
		return
	}
	fileHeader, cleanup, err := multipartHeader(fileName, body)
	if err != nil {
		return
	}
	defer cleanup()
	for _, link := range links {
		metadata := map[string]string{"document_library_id": documentID, "document_library_version": fmt.Sprint(version)}
		writeCtx, replaceErr := h.linkWriteContext(c, link.KnowledgeBaseID)
		var knowledge *types.Knowledge
		if replaceErr == nil {
			knowledge, replaceErr = h.knowledgeService.ReplaceKnowledgeFile(writeCtx, link.KnowledgeID, fileHeader, fileName, metadata)
		}
		status := "processing"
		pendingVersion := version
		syncedVersion := link.SyncedVersion
		lastError := ""
		if replaceErr != nil && (knowledge == nil || knowledge.ID == "" || !errors.As(replaceErr, new(*types.DuplicateKnowledgeError))) {
			status = "failed"
			pendingVersion = 0
			lastError = replaceErr.Error()
		} else if knowledge != nil && knowledge.ParseStatus == types.ParseStatusCompleted {
			status = "synced"
			syncedVersion = version
			pendingVersion = 0
		}
		_ = h.db.WithContext(c.Request.Context()).Model(&types.DocumentLibraryLink{}).
			Where("tenant_id = ? AND id = ?", tenantID, link.ID).
			Updates(map[string]any{"sync_status": status, "pending_version": pendingVersion,
				"synced_version": syncedVersion, "last_error": lastError, "updated_at": time.Now()}).Error
	}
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
	if err := h.db.WithContext(c.Request.Context()).Where("tenant_id = ? AND id = ?", tenantID, c.Param("id")).First(&document).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "文档不存在"})
		return
	}
	var versions []types.DocumentLibraryVersion
	if err := h.db.WithContext(c.Request.Context()).Where("tenant_id = ? AND document_id = ?", tenantID, document.ID).
		Order("version DESC").Find(&versions).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "版本记录读取失败"})
		return
	}
	for i := range versions {
		versions[i].ObjectPath = ""
		versions[i].SearchTextPath = ""
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": versions})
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
		Where("tenant_id = ? AND id = ?", tenantID, c.Param("id")).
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
	if err := h.db.WithContext(c.Request.Context()).Where("tenant_id = ? AND id = ?", tenantID, c.Param("id")).First(&document).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "文档不存在"})
		return
	}
	var source types.DocumentLibraryVersion
	if err := h.db.WithContext(c.Request.Context()).Where("tenant_id = ? AND document_id = ? AND version = ?",
		tenantID, document.ID, c.Param("version")).First(&source).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "历史版本不存在"})
		return
	}
	storage, err := documentLibraryFileService(c, tenantID, source.ObjectPath, h.fileService, h.tenantService, h.storageResolver)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"success": false, "message": "无法连接文档存储"})
		return
	}
	nextVersion := document.CurrentVersion + 1
	objectPath, err := storage.CopyFile(c.Request.Context(), source.ObjectPath, tenantID,
		fmt.Sprintf("doclib-%s-v%d-%s", document.ID, nextVersion, filepath.Base(source.FileName)))
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"success": false, "message": "历史版本恢复失败"})
		return
	}
	userID, _ := c.Get(types.UserIDContextKey.String())
	createdBy, _ := userID.(string)
	restored := types.DocumentLibraryVersion{
		ID: uuid.NewString(), DocumentID: document.ID, TenantID: tenantID, Version: nextVersion,
		FileName: source.FileName, FileType: source.FileType, FileSize: source.FileSize,
		FileHash: source.FileHash, ObjectPath: objectPath, SearchTextPath: source.SearchTextPath,
		ParseStatus: source.ParseStatus, CreatedBy: createdBy,
	}
	err = h.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&restored).Error; err != nil {
			return err
		}
		if err := tx.Model(&document).Updates(map[string]any{"current_version": nextVersion, "updated_at": time.Now()}).Error; err != nil {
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
			return tx.Create(&terms).Error
		}
		return nil
	})
	if err != nil {
		_ = storage.DeleteFile(c.Request.Context(), objectPath)
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "历史版本记录保存失败"})
		return
	}
	if restoredBytes, readErr := h.readStoredObject(c, tenantID, restored.ObjectPath); readErr == nil {
		h.syncLinkedKnowledgeBases(c, document.ID, nextVersion, restoredBytes, restored.FileName)
	}
	restored.ObjectPath = ""
	restored.SearchTextPath = ""
	c.JSON(http.StatusCreated, gin.H{"success": true, "data": restored})
}

func (h *DocumentLibraryHandler) DownloadVersion(c *gin.Context) {
	tenantID := documentLibraryTenant(c)
	var version types.DocumentLibraryVersion
	if err := h.db.WithContext(c.Request.Context()).Where("tenant_id = ? AND document_id = ? AND version = ?",
		tenantID, c.Param("id"), c.Param("version")).First(&version).Error; err != nil {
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
		if len([]rune(term)) >= 2 {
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
