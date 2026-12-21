package service

import (
	"fmt"
	"testing"

	filesvc "github.com/Tencent/WeKnora/internal/application/service/file"
	mv "github.com/Tencent/WeKnora/internal/masterversion"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestMasterTrashPhysicalCleanup(t *testing.T) {
	for _, shared := range []bool{false, true} {
		t.Run(fmt.Sprintf("shared_%t", shared), func(t *testing.T) {
			f := newDocumentWriteFixture(t)
			catalog, _ := newResourceCatalogForTest(t)
			physical := filesvc.NewLocalFileService(t.TempDir(), "")
			f.svc.resourceCatalog = catalog
			f.svc.fileSvc = filesvc.NewResourceCatalogFileService(physical, catalog)
			path, err := f.svc.fileSvc.SaveBytes(f.ctx, []byte("bin example"), 7, "sample.txt", false)
			require.NoError(t, err)
			require.NoError(t, catalog.Bind(f.ctx, path, types.ResourceOwnerKnowledge, "doc", types.ResourceRelationSourceFile))
			if shared {
				require.NoError(t, catalog.Bind(f.ctx, path, types.ResourceOwnerKnowledge, "other-doc", types.ResourceRelationSourceFile))
			}
			require.NoError(t, f.db.AutoMigrate(&mv.Revision{}, &mv.Decision{}))
			require.NoError(t, f.db.Model(&types.Knowledge{}).Where("id=?", "doc").Updates(map[string]any{"file_path": path, "type": "file", "file_hash": "test"}).Error)
			scope := mv.Scope{TenantID: 7, KBID: "kb", FamilyID: "doc"}
			require.NoError(t, f.db.Create(&mv.Revision{Scope: scope, KnowledgeID: "doc", Version: 1, FileHash: "test"}).Error)
			require.NoError(t, mv.ChangeBin(f.db, 7, "kb", "tester", []mv.BinEntry{{FamilyID: "doc", Versions: 1}}, false))
			require.Error(t, f.svc.DeleteKnowledgeList(f.ctx, []string{"doc"}))
			source, _, err := catalog.ResolvePath(f.ctx, path)
			require.NoError(t, err)
			reader, err := physical.GetFile(f.ctx, source)
			require.NoError(t, err)
			reader.Close()
			bin, err := mv.BinEntries(f.db, 7, "kb", nil)
			require.NoError(t, err)
			require.NoError(t, mv.Purge(f.ctx, f.db, 7, "kb", "admin", bin, f.svc.DeleteKnowledgeList))
			reader, err = physical.GetFile(f.ctx, source)
			if shared {
				require.NoError(t, err)
				reader.Close()
			} else {
				require.Error(t, err)
			}
		})
	}
}
