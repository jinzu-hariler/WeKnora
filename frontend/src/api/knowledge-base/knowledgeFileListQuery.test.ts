import assert from 'node:assert/strict';
import test from 'node:test';

import { buildListKnowledgeFilesQuery } from './knowledgeFileListQuery';

test('知识文件列表请求会传递排序字段和方向', () => {
  const query = new URLSearchParams(buildListKnowledgeFilesQuery({
    page: 2,
    page_size: 35,
    sort_by: 'file_name',
    sort_order: 'asc',
    folder_path: '',
  }));

  assert.equal(query.get('page'), '2');
  assert.equal(query.get('page_size'), '35');
  assert.equal(query.get('sort_by'), 'file_name');
  assert.equal(query.get('sort_order'), 'asc');
  assert.equal(query.get('folder_path'), '');
});

test('仅文档库列表请求排除回收站', () => {
  const page = { page: 1, page_size: 20 };
  assert.equal(new URLSearchParams(buildListKnowledgeFilesQuery(page)).has('master_library'), false);
  const query = buildListKnowledgeFilesQuery({ ...page, master_library: true });
  assert.equal(new URLSearchParams(query).get('master_library'), 'true');
});
