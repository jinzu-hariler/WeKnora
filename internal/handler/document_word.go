package handler

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/richardlehane/mscfb"
)

// A .docx extension is sometimes attached to a binary Word file. Only
// recognize a top-level Word stream, not an embedded object in another file.
func binaryWordDocument(body []byte) bool {
	if !bytes.HasPrefix(body, []byte("\xd0\xcf\x11\xe0\xa1\xb1\x1a\xe1")) {
		return false
	}
	storage, err := mscfb.New(bytes.NewReader(body))
	if err != nil {
		return false
	}
	for _, entry := range storage.File {
		if len(entry.Path) == 0 && entry.Name == "WordDocument" && entry.Size > 0 {
			return true
		}
	}
	return false
}

func wordCopyName(name string) string {
	return strings.TrimSuffix(name, filepath.Ext(name)) + ".doc"
}

// Keep the original bytes in the document library. Convert only the KB copy.
func knowledgeWordCopy(ctx context.Context, name string, body []byte) (string, []byte, error) {
	if !strings.EqualFold(filepath.Ext(name), ".docx") {
		return name, body, nil
	}
	if binaryWordDocument(body) {
		return wordCopyName(name), body, nil
	}
	endpoint := os.Getenv("WEKNORA_WORD_CONVERTER")
	if endpoint == "" {
		return name, body, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return "", nil, fmt.Errorf("DOCX 转换服务配置错误")
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return "", nil, fmt.Errorf("DOCX 转换服务暂不可用，请重试")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", nil, fmt.Errorf("DOCX 转为 DOC 失败（%d），请检查文件是否完整且未加密", resp.StatusCode)
	}
	result, err := io.ReadAll(io.LimitReader(resp.Body, maxDocumentLibraryUploadSize+1))
	if err != nil || len(result) > maxDocumentLibraryUploadSize || !binaryWordDocument(result) {
		return "", nil, fmt.Errorf("转换结果无效或超过 100 MB")
	}
	return wordCopyName(name), result, nil
}

func prepareWordUpload(ctx context.Context, file *multipart.FileHeader, name string) (*multipart.FileHeader, func(), error) {
	stream, err := file.Open()
	if err != nil {
		return nil, nil, err
	}
	defer stream.Close()
	content, err := io.ReadAll(io.LimitReader(stream, maxDocumentLibraryUploadSize+1))
	if err != nil || len(content) > maxDocumentLibraryUploadSize {
		return nil, nil, fmt.Errorf("无法读取 Word 文件或超过 100 MB")
	}
	copyName, body, err := knowledgeWordCopy(ctx, name, content)
	if err != nil {
		return nil, nil, err
	}
	if copyName == name {
		return file, func() {}, nil
	}
	return multipartHeader(copyName, body)
}
