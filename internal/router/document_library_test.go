package router

import (
	"net/http/httptest"
	"testing"

	"github.com/Tencent/WeKnora/internal/handler"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestDocumentLibraryRetiredRoutes(t *testing.T) {
	engine := gin.New()
	guards := newRBACGuards(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	RegisterDocumentLibraryRoutes(engine.Group("/api/v1"), &handler.DocumentLibraryHandler{}, guards)
	// No dependencies are installed. A retired request must not even reach a handler.
	for _, method := range []string{"GET", "POST", "PUT"} {
		for _, path := range []string{"/media", "/media/preview", "/media/file/export", "/media/file/retry", "/media-agent", "/media-agent/settings", "/media-agent/test", "/media-agent/runs"} {
			w := httptest.NewRecorder()
			engine.ServeHTTP(w, httptest.NewRequest(method, "/api/v1/document-library"+path, nil))
			require.Equal(t, 404, w.Code, method+" "+path)
		}
	}
	for _, route := range engine.Routes() {
		require.NotContains(t, route.Path, "/document-library/media")
	}
}
