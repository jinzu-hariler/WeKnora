# WeKnora 服务器迁移包

将整个项目目录上传到 Linux x86_64 服务器。服务器需要 Docker Engine、Docker Compose v2.30 或更新版本、gzip、tar、curl 和足够的磁盘空间。首次恢复需要同时容纳镜像压缩包、展开后的镜像和运行数据，建议至少留 35 GB 可用空间。

在项目根目录运行以下命令。

```bash
sudo bash docker/migration/start.sh
```

完成后访问 `http://服务器IP:9663/login`，使用原来的 WeKnora 账号。开放服务器防火墙的 9663 端口。使用域名访问时，在启动命令前设置 `SERVER_HOST=实际域名`。更改监听端口可以设置 `PORT`，更改监听地址可以设置 `BIND_ADDRESS`。

```bash
sudo env SERVER_HOST=weknora.example.com PORT=9663 bash docker/migration/start.sh
sudo bash docker/migration/status.sh
sudo bash docker/migration/stop.sh
```

首次启动校验 SHA256、导入镜像、恢复文件和 PostgreSQL，再启动应用。后续运行同一启动命令会复用服务器上的数据。`.prepared` 表示数据库恢复完成，`.restore-in-progress` 表示恢复中断，需保留现场并检查日志。恢复脚本拒绝覆盖已有运行目录。

## 包含的内容

- `backups/postgres.dump` 保存知识库、向量、Wiki、版本链、用户和应用配置。数据库快照数量和导出时间见 `manifest.json`。
- `backups/files.tar.gz` 保存上传原件、附件和图片。
- `backups/auth.tar.gz` 保存 DocReader 认证文件。
- `backups/redis.rdb` 保存 Redis 快照，包括后台任务。
- `backups/node.tar.gz` 和 `backups/deps.tar.gz` 保存当前前端的 Node 和依赖。
- `backups/runtime.tar.gz` 保存当前已编译的后端、媒体处理依赖、前端源码、迁移文件和配置。
- `backups/build-toolchain.tar.gz` 额外保留本机编译工具依赖，供后续开发使用。
- `images.tar.gz` 保存此次运行用到的五个 Linux amd64 镜像。
- `private/*.env` 保存数据库密码、应用密钥和本机模型配置。

`runtime` 是首次恢复后生成的可写运行数据目录。后续修改项目代码需要重新构建并更新对应的运行副本。

## 网络和运行方式

前后端沿用当前 9663 环境的运行方式，前端由 Vite 提供源码页面。容器配置 `unless-stopped`，服务器 Docker 服务启动后可自动恢复。外部供应商继续使用已配置的专用转发。

当前 Qwen 模型地址为 `192.168.11.1:8686`。服务器必须能访问该内网地址，或者部署后在模型设置和 `private/app.env` 的 `LOCAL_CHAT_RELAY_ORIGIN`、`compose.json` 的 `model-relay.environment.MODEL_HTTP` 中配套更新。模型服务本身在这份迁移包之外。

这是一份运行期间导出的数据快照。PostgreSQL 使用一致性快照，Redis 使用独立的 RDB 快照，文件存储在数据库导出后打包。快照后的本机修改需要再次迁移。正式切换时应避免本机和服务器同时消费相同的定时任务，停用原环境后再投入使用服务器环境。

包内包含账号数据、上传文件和密钥，请通过受控渠道传输并限制服务器目录访问。数据、私有配置和镜像归档已由本目录 `.gitignore` 排除。

## 验证与日志

```bash
cd docker/migration
sha256sum --check --quiet SHA256SUMS
sudo docker compose -p weknora-portable -f compose.json logs --tail 100 app
sudo docker compose -p weknora-portable -f compose.json exec -T postgres psql -U weknora -d weknora -c 'SELECT count(*) FROM knowledges WHERE deleted_at IS NULL;'
```

导出端已核对 Compose 配置、归档内容、数据库备份可读性和文件校验。服务器首次完整启动、模型鉴权和浏览器访问需要在目标服务器验收。
