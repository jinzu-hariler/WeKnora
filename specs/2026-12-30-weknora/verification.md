# WeKnora · 本地验收记录

[规格](./spec.md) · [50 项验收清单](./acceptance.md) · 2026-12-30 · 执行人 Codex

<a id="library-entry"></a>

## 追加验收 · 共享文档库入口

首轮上线按约定没有建立真实整库授权。随后经单独确认，主空间管理员在本机通过「管理共享」绑定一个指定共享空间。新授权只指向原库。未迁移文件，未更改知识库分享或成员角色。以下为新增入口的验收结果，后文的截图和计数保留首轮验收时的状态。

| 检查 | 结果 |
| --- | --- |
| 成员登录个人空间 | 个人库为空且只有一个共享库，首次进入即显示全部共享文档。页面同时显示授权来源、归属空间和编辑者角色。 |
| 卡片及详情 | 在「共享空间」点卡片里的「文档库 1」，或进入空间详情，选择「文档库 → 打开文档库」，均打开同一主库。主空间管理员从自己的共享空间卡片进入时显示「本空间」和「管理共享」。 |
| 刷新与手选 | 切回「本空间」后刷新仍为 0 份。经共享入口再打开后刷新，文档数与主库一致。验收会话已切回原工作区。 |
| 双标签页 | 复现其他标签页切换工作区后，旧页的空间名与请求来源不一致。修正后同时打开主空间和个人空间，前者从卡片进入显示自有库及管理共享，后者选择「共享给我」和从卡片进入均显示编辑者。刷新后仍为正确来源。修正后本次检查的 30 条文档库审计记录全部为 200。 |
| 范围 | 本机单独授权的绑定按成员的编辑者权限生效。文档、版本、关联、待核验及成员关系的数据库记录摘要与原基线一致。核查任务在绑定前已有运行记录，本次没有调整其设置。 |
| 代码回归 | 文档库、上传、共享空间、登录刷新、批量下载和语言资源共 177 项前端测试通过。应用入口、改动页面及其依赖的 `vue-tsc --noEmit` 检查通过。见[选择与路径](../../frontend/src/views/knowledge/documentLibrarySharing.test.ts)、[页面权限与刷新](../../frontend/src/views/knowledge/documentLibraryPage.test.ts)、[请求空间](../../frontend/src/utils/libraryWorkspace.test.ts)和[空间详情](../../frontend/src/views/organization/OrganizationMemberSearch.test.ts)。 |

## 首轮交付与边界

- 本地 `main@9af6cff23` 工作区，9663 开发环境。开发后端 SHA-256 为 `f646f7685534975cfba65f3417cf80feb1d6cc80011d25b6510db0ba130fac66`。本次只替换 `app`，其余 9 个容器 ID 一致。未发布到远程。
- 写入验收均为虚构的 A 主空间、B 个人空间、C 无关空间、S 和 T 协作组织。A 管理员发起共享，B 的角色从查看者、编辑者到共享管理员分别验证。PostgreSQL 使用独立 schema 和回滚事务，SQLite、原件目录及角色会话均隔离。没有授权真实成员或触发真实任务。
- 基于本地 Vite 的浏览器验收分三组。文档库使用测试身份及 Go HTTP 处理器，38 次请求。来源切换、智能体和核查组件使用模拟响应，43 次请求。Wiki 取消、确认和复检另有 5 次请求。Computer Use 在未登录的后台浏览器检查了 `/platform/documents`、`/platform/agents`，均正确进入登录页。登录态验收使用隔离会话。
- 联合验收使用真实上传、版本、权限、数据库和检索可见性逻辑。解析器、向量库与外部知识服务用可计数的测试替身，Wiki 引用由样本构造。核查模型另用 18 组虚构材料实测。未在公司文档上运行全库核查。

## LIB · 15 项通过

代码证据见[共享权限与版本用例](../../internal/handler/document_library_shares_test.go)、[主库管理用例](../../internal/handler/document_workspace_test.go)、[版本和副本用例](../../internal/handler/document_activation_test.go)和[联合用例](../../internal/handler/document_sharing_flow_test.go)。

| 用例 | 实测结果 |
| --- | --- |
| LIB-01a、01b | 单独分享知识库时，整库来源为空，指定 A 返回 403。A 确认前可见[范围和权限](./evidence/owner.png)，缺少确认返回 400。重复绑定只展示一个 A。 |
| LIB-01c、01d | [编辑者](./evidence/share-editor.png)访问 A 的列表、目录、待核验和回收站。A 后续新增可见。切换来源及刷新后原请求仍属原库，B 的同名内容独立。 |
| LIB-01e | 合并 S 编辑与 T 查看两条路径。撤销 S 后只读，旧写请求返回 403。两条都撤销后整库访问被拒。 |
| LIB-02a | [查看者](./evidence/share-viewer.png)只看到生效 V1。草稿 V2 的正文和标题、隐藏知识库、源配置、原件下载地址均不可得。 |
| LIB-02b、02c | B 可上传到子目录、移动、核验和追加版本。V2 待审时 V1 有效，编辑者无法审批或通过重解析绕过。共享管理员[批准 V2](./evidence/share-approved.png)后才发布。恢复旧版生成 V3，重新检查生效条件。 |
| LIB-02d、02e | 回收后副本退出检索，恢复仅返回有效版本。共享管理员无绑定、解绑、永久删除和清空权限。主库管理员须确认 `DELETE`，仅移除选中的原件和受管副本。独立知识文件及未选文档保留。 |
| LIB-02f | B 个人空间所有者受共享角色约束。调用空间只读时取只读上限。只有另获写权限的知识库可手动关联。 |
| LIB-03a、03b | 替换来源、文档、版本或混入其他空间 ID，均无权读取或整批拒绝。退出、降权、删除组织、撤权和上传提交前撤销均验证。 |
| LIB-03c | 交错提交时后到的旧版本请求返回 409。故意令媒体库同步失败，重试只更新该库，重复重试未增加写入。审计记录包含真实操作者、来源、共享路径、目标及结果。 |
| LIB-03d | 原有无来源请求留在调用空间。API Key、代理执行及自动化没有新增整库授权。 |

## FACT · 26 项通过

[18 组输入与期望](../../internal/handler/testdata/wiki_fact_cases.json) · [实测返回值](evidence/wiki-model.json) · [规则测试](../../internal/handler/wiki_fact_rules_test.go) · [修正与复检测试](../../internal/handler/wiki_fact_review_test.go) · [原文对照](evidence/fact.png)

核查模型 `qwen3.8-27b`，规则 `2`，提示词见 [factPrompt](../../internal/handler/wiki_fact_review.go)，正文 SHA-256 为 `9e3bf7dba00162cc9b00827b1b3322ea9879ca37af2e917dff533b2d984c4a8f`。18 个虚构案例均符合预期。固定结果、模型实测结果分别在手动、增量、定时三条处理路径回放，各 54 次。回放不再请求模型。样本覆盖本次判定边界，不能据此推定所有实际材料都能准确核查。

| 用例 | 实测状态 | 业务含义 |
| --- | --- | --- |
| FACT-02a、02k、02n | `source` × 3 | 同榜同期第一与第三、有效期重叠的相反政策、相同口径不同报价。文件冲突只给出双方证据和建议。 |
| FACT-02r | `wiki` × 1 | Wiki 写 48 小时，唯一原文为 24 小时。提供修正建议，须人工确认。 |
| FACT-02g | `uncertain` × 1 | 缺榜单与统计期，不计冲突，不宣告通过。 |
| FACT-02b～02f、02h～02j、02l、02m、02o～02q | `clear` × 13 | 日榜、榜单、地域、指标或主体有别，排名可兼容，单位可换算，近似值相容，适用人群和价格类型不同，或仅为建议、预测和遗漏。 |

| 用例 | 实测结果 |
| --- | --- |
| FACT-01a、01b | 手动、增量、定时共用规则。关闭时无自动请求。排除未发布页、非正文页、无效版本和未引用资料。同一原件两片段不能充当两份文件。 |
| FACT-02s | 伪造、缺失或引用错误的证据不能立案。重复句、表格、代码及无法安全定位的文本不可一键替换。 |
| FACT-03a、03b | 当前有效冲突才进入待处理计数和分页。重复检查不重复提醒，同一快照遇到超时或不确定仍保留已有冲突。版本变化后旧建议失效。 |
| FACT-03c、03d | 取消不写入。确认只修改目标 Wiki 原句并复检。原件冲突需更正文件或有效来源，未更新不可直接结案。 |
| FACT-03e | 旧记录保留，旧建议禁用。允许用新规则直接核查旧误报。上传相似度与原生 Wiki 问题独立。 |

## RET · 7 项通过

[两张业务卡片](evidence/agents.png) · [路由测试](../../internal/router/document_library_test.go) · [调度测试](../../internal/handler/business_agent_test.go) · [待核验测试](../../internal/handler/document_pending_test.go)

| 用例 | 实测结果 |
| --- | --- |
| RET-01a、01b | 业务卡片只保留分流和知识核查。文档库及知识库已移除专用 JSON、ZIP、重试与搜索管理入口。六套语言资源同步清理，通用搜索、下载及媒体分流保留。 |
| RET-02a | 路由层对 8 条退役路径的 GET、POST、PUT 共 24 种组合均返回 404。旧调度动作返回 400。实际开发环境未登录请求先由统一鉴权返回 401。 |
| RET-02b、02c | 隔离库放入排队、暂挂、完成三种旧记录。批量启停、上传、待核验恢复、换版、双库同步后旧状态均不变。联合场景只发生两次分流与两次核查，点位提取、点位联网调用均为 0。 |
| RET-03a | 检查开发 Compose、迁移包 Compose 和导出脚本，不再挂载点位脚本及专用资料。验证 SQLite、PostgreSQL 新建、升级、回退及重新应用。原始迁移保留。 |
| RET-03b | 用基线处理器和隔离数据库演练回退，模拟过期租约，旧提取开关和联网配置分别保留。旧业务总控停止时，旧任务选择、索引和联网调度均未领取任务。实际环境没有降级。回退前须先保持旧提取总控停止并移除旧选择参数。 |

## 联合验收 · 2 项通过

1. **E2E-01**　[跨空间上传到 Wiki 复检](../../internal/handler/document_sharing_flow_test.go)。B 上传同榜同期第 1 和第 3 两份材料，分别同步到两个知识库。发现一项冲突。更正版暂存后重新读取相似度、核对正文差异、提交 V2。编辑者无审批权。管理员批准，故意使一个目标库同步失败。重试后只读到生效版，复检通过。
2. **E2E-02**　[多路径、撤权和并发](../../internal/handler/document_library_shares_test.go)。A 撤销最后一条路径后，B 旧链接、历史、下载、待核验和回收站请求都被拒绝。迟到的用户任务不能再领取授权。A 原件、B 私人文件和单独分享的知识库仍可按原权限访问。

## 首轮工程检查与本地切换

| 检查 | 结果 |
| --- | --- |
| 后端回归 | `internal/handler`、`internal/router`、`internal/masterversion`、`internal/middleware` 使用 `-short -tags anydoc -count=1`。最终通过 1,025 个顶层测试，跳过 0。 |
| 专项测试 | SQLite 固定结果和实测回放分别通过 33 项。PostgreSQL 隔离事务通过 8 项共享与联动测试。数据库迁移专项通过 19 项。各组有重叠，不能相加。 |
| 前端 | 上传队列、文档相关逻辑和多语言审计 46 项通过。改动页面、组件及其依赖图通过 `vue-tsc --noEmit`，未做全仓类型检查。 |
| 数据库 | 本地 PostgreSQL 从 162 升至 164，`dirty=false`。授权表初始为空。旧核查记录标记为规则 1，正文载荷汇总摘要不变。 |
| 只读核对 | 切换前后按主键排序比较记录摘要。文档、版本、关联、待核验、提取归档、组织成员关系及业务控制记录均一致。没有重算原件二进制内容。 |
| 任务与服务 | 媒体及核查总控仍为停止，已启用的旧自动化、媒体执行中租约、到期分流及可执行巡检均为 0。容器内 `http://localhost:8080/health` 返回 200 和 `{"status":"ok"}`，进程内文件与本地新构建校验一致。9663 由 Vite 提供页面，未使用该端口的 HTML 判断后端健康。 |

**回归环境说明**　第一次未隔离运行时，1,024 项中有 2 项失败。基线也可以复现。`TestPutTenantParserConfigAdminPreservesRedactedSecrets` 用到的 `example.com` 在本机解析到保留地址，触发出站地址检查。`TestEmbedHostBoundVisitorIsolationAndRecovery` 偶发 SQLite 内存连接缺少临时表。后者按独立进程重复运行，基线 19/20，新版 20/20。最终使用原测试文件和原断言，只有测试进程的独立挂载空间固定了测试域名的解析，按包串行运行。没有更改系统 DNS、应用安全配置或业务服务的网络。新增清空回收站用例后总数为 1,025。

**离线复查**　以下命令在已具备项目 Go 和 AnyDoc 工具链的 Linux 环境、仓库根目录执行。已按下方命令验证回放通过。测试读取本次实测输出，无需模型凭据，不启动服务。

```bash
python3 - <<'PY'
import json, os, pathlib, subprocess, tempfile
responses = json.loads(pathlib.Path("specs/2026-12-30-weknora/evidence/wiki-model.json").read_text())
assert sorted(responses) == list("abcdefghijklmnopqr")
with tempfile.TemporaryDirectory() as folder:
    for key, value in responses.items():
        pathlib.Path(folder, key + ".json").write_text(json.dumps(value, ensure_ascii=False))
    env = dict(os.environ, WEKNORA_FACT_FIXTURES=folder)
    flags = "-extld=/usr/bin/gcc -extldflags=-Wl,--no-keep-memory -X google.golang.org/protobuf/reflect/protoregistry.conflictPolicy=warn"
    subprocess.run(["go", "test", "-tags", "anydoc", "-ldflags", flags, "-count=1",
                    "-run", "^TestWikiFactCases$", "./internal/handler"],
                   env=env, check=True)
PY
```
