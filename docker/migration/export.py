"""Export the running local 9663 environment without restarting its services.

Run as root inside Ubuntu WSL with Docker available. Archives contain secrets.
"""
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import tarfile
from datetime import datetime, timezone

ROOT = Path(__file__).resolve().parent
PROJECT = ROOT.parents[1]
BACKUPS = ROOT / "backups"


def file_digest(path):
    digest = hashlib.sha256()
    with path.open("rb") as stream:
        for chunk in iter(lambda: stream.read(4 << 20), b""):
            digest.update(chunk)
    return digest.hexdigest()


def finalize():
    counts = json.loads((ROOT / "manifest.json").read_text())["database_snapshot_counts"]
    checks = ["DO $$ BEGIN"]
    for table, expected in counts.items():
        if table not in ("knowledges", "wiki_pages", "resources", "knowledge_bases") or not isinstance(expected, int):
            raise ValueError("Unexpected snapshot count")
        checks.append(f"IF (SELECT count(*) FROM {table} WHERE deleted_at IS NULL) <> {expected} THEN RAISE EXCEPTION 'Snapshot count mismatch for {table}'; END IF;")
    checks.append("END $$;\n")
    (BACKUPS / "verify-counts.sql").write_text("\n".join(checks))
    hashes = []
    for path in sorted(ROOT.rglob("*")):
        if path.is_file() and path.name not in ("SHA256SUMS", ".gitignore") and not path.name.endswith(".partial"):
            hashes.append(file_digest(path) + "  " + path.relative_to(ROOT).as_posix())
    (ROOT / "SHA256SUMS").write_text("\n".join(hashes) + "\n")


def run(args, **kwargs):
    return subprocess.run(args, check=True, **kwargs)


def output(args):
    return subprocess.check_output(args, text=True)


def archive(source, destination, excludes=()):
    print("Archiving " + destination.name, flush=True)
    command = ["tar", "--numeric-owner", *["--exclude=" + item for item in excludes],
               "-C", str(source), "-czf", str(destination) + ".partial", "."]
    run(command)
    Path(str(destination) + ".partial").replace(destination)


def main():
    if os.geteuid() != 0:
        raise SystemExit("Run export.py as root inside WSL.")
    if (ROOT / ".prepared").exists() or (ROOT / "runtime").exists():
        raise SystemExit("A restored environment already exists here. Export to a separate project copy.")
    if (ROOT / "manifest.json").exists():
        raise SystemExit("An export already exists. Preserve it before creating a fresh export.")
    BACKUPS.mkdir(exist_ok=True)
    private = ROOT / "private"
    private.mkdir(mode=0o700, exist_ok=True)
    compose = ["docker", "compose", "--env-file", "/dev/null", "-p", "weknora-tree",
               "-f", "common.yml", "-f", "9663.yml", "-f", ".private/models.yml", "-f", "dev.yml"]
    config = json.loads(subprocess.check_output(compose + ["config", "--format", "json"],
                                               cwd=PROJECT / "local-tree"))
    inspect = json.loads(output(["docker", "inspect", "weknora-tree-app-1"]))[0]
    # Match exactly the executable currently mounted in the running backend.
    mounts = {mount["Destination"]: mount["Source"] for mount in inspect["Mounts"]}
    if any("\n" in str(value) or "\r" in str(value) for value in config["services"]["app"]["environment"].values()):
        raise SystemExit("Multiline environment values require explicit export handling.")
    environment = config["services"]["app"].pop("environment")
    (private / "app.env").write_text("".join(f"{key}={value}\n" for key, value in environment.items()))
    database_password = environment.get("DB_PASSWORD")
    if not database_password:
        raise SystemExit("Missing database password.")
    (private / "postgres.env").write_text("POSTGRES_USER=weknora\nPOSTGRES_DB=weknora\nPOSTGRES_PASSWORD=" + database_password + "\n")
    config["services"]["app"]["env_file"] = [{"path": "./private/app.env", "format": "raw"}]
    config["services"]["postgres"]["env_file"] = [{"path": "./private/postgres.env", "format": "raw"}]
    volume_paths = {}
    for service in config["services"].values():
        for mount in service.get("volumes", []):
            if mount["type"] == "volume":
                name = config["volumes"][mount["source"]].get("name", mount["source"])
                volume_paths[name] = output(["docker", "volume", "inspect", "-f", "{{.Mountpoint}}", name]).strip()
    locations = {
        "/var/lib/postgresql/data": "postgres", "/data/files": "files", "/run/docreader-auth": "auth",
        "/data": "redis", "/src": "frontend", "/src/node_modules": "deps", "/opt/node": "node",
        "/app/WeKnora-dev": "backend/WeKnora", "/opt/media-python": "media-python",
        "/opt/media-reference": "media-reference", "/app/migrations": "migrations",
        "/app/config/config.yaml": "config/config.yaml", "/relay.py": "scripts/model_relay.py",
        "/word_converter.py": "scripts/word_converter.py",
    }
    for name, service in config["services"].items():
        service.pop("build", None)
        service.pop("labels", None)
        service["restart"] = "unless-stopped"
        for mount in service.get("volumes", []):
            target = mount["target"]
            if target not in locations:
                raise SystemExit("Unhandled mount target: " + target)
            mount.update(type="bind", source="./runtime/" + locations[target])
            mount.pop("volume", None)
            mount["bind"] = {"create_host_path": False}
        for network in service.get("networks", {}).values():
            if isinstance(network, dict):
                network.pop("aliases", None)
        if name == "ui9663":
            for port in service["ports"]:
                port["host_ip"] = "${BIND_ADDRESS:-0.0.0.0}"
                port["published"] = "${PORT:-9663}"
            # Vite remains the current source frontend. Explicitly allow the server's domain.
            service.setdefault("environment", {})["__VITE_ADDITIONAL_SERVER_ALLOWED_HOSTS"] = "${SERVER_HOST:-localhost}"
    config.pop("volumes", None)
    config["name"] = "weknora-portable"
    for network in config.get("networks", {}).values():
        network.pop("name", None)
    (ROOT / "compose.json").write_text(json.dumps(config, indent=2) + "\n")
    # Include every mount outside the checkout, plus a fixed copy of code/config.
    staging = ROOT / ".runtime-staging"
    if staging.exists():
        raise SystemExit("Unexpected existing staging directory.")
    staging.mkdir()
    try:
        (staging / "backend").mkdir()
        shutil.copy2(mounts["/app/WeKnora-dev"], staging / "backend/WeKnora")
        for target in ("/opt/media-python", "/opt/media-reference"):
            shutil.copytree(mounts[target], staging / locations[target], symlinks=True)
        shutil.copytree(PROJECT / "migrations", staging / "migrations")
        shutil.copytree(PROJECT / "config", staging / "config")
        shutil.copytree(PROJECT / "frontend", staging / "frontend", symlinks=True,
                        ignore=shutil.ignore_patterns("node_modules", ".vite", "dist", ".git"))
        (staging / "scripts").mkdir()
        for filename in ("model_relay.py", "word_converter.py"):
            shutil.copy2(PROJECT / "local-tree" / filename, staging / "scripts" / filename)
        archive(staging, BACKUPS / "runtime.tar.gz")
    finally:
        shutil.rmtree(staging)
    print("Exporting consistent PostgreSQL snapshot", flush=True)
    psql = subprocess.Popen(["docker", "exec", "-i", "weknora-tree-postgres-1", "psql", "-XqAt", "-v", "ON_ERROR_STOP=1", "-U", "weknora", "-d", "weknora"],
                            stdin=subprocess.PIPE, stdout=subprocess.PIPE, text=True, bufsize=1)
    try:
        psql.stdin.write("BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY; SELECT pg_export_snapshot();\n")
        psql.stdin.flush()
        snapshot = psql.stdout.readline().strip()
        if not snapshot:
            raise RuntimeError("Could not acquire database snapshot.")
        psql.stdin.write("SELECT json_build_object('knowledges',(SELECT count(*) FROM knowledges WHERE deleted_at IS NULL),'wiki_pages',(SELECT count(*) FROM wiki_pages WHERE deleted_at IS NULL),'resources',(SELECT count(*) FROM resources WHERE deleted_at IS NULL),'knowledge_bases',(SELECT count(*) FROM knowledge_bases WHERE deleted_at IS NULL));\n")
        psql.stdin.flush()
        counts = json.loads(psql.stdout.readline())
        with (BACKUPS / "postgres.dump.partial").open("wb") as archive_file:
            run(["docker", "exec", "weknora-tree-postgres-1", "pg_dump", "-U", "weknora", "-d", "weknora", "-Fc", "--snapshot=" + snapshot], stdout=archive_file)
        psql.stdin.write("COMMIT;\n")
        psql.stdin.close()
        if psql.wait() != 0:
            raise RuntimeError("Snapshot session failed.")
        (BACKUPS / "postgres.dump.partial").replace(BACKUPS / "postgres.dump")
    finally:
        if psql.poll() is None:
            psql.terminate()
            psql.wait()
    for name in ("files", "auth", "node", "deps"):
        archive(Path(volume_paths["weknora-tree-" + name]), BACKUPS / (name + ".tar.gz"))
    # Redis's replication snapshot captures an internally consistent RDB while AOF remains live.
    print("Exporting Redis queue snapshot", flush=True)
    run(["docker", "exec", "weknora-tree-redis-1", "redis-cli", "--rdb", "/tmp/weknora-migration.rdb"], stdout=subprocess.DEVNULL)
    run(["docker", "cp", "weknora-tree-redis-1:/tmp/weknora-migration.rdb", str(BACKUPS / "redis.rdb")])
    run(["docker", "exec", "weknora-tree-redis-1", "rm", "/tmp/weknora-migration.rdb"])
    archive(Path("/root/.local/share/weknora-tree/toolchain"), BACKUPS / "build-toolchain.tar.gz")
    images = sorted({service["image"] for service in config["services"].values()})
    identities = json.loads(output(["docker", "image", "inspect", *images]))
    print("Exporting five Docker images (this can take several minutes)", flush=True)
    with (ROOT / "images.tar.gz.partial").open("wb") as compressed:
        saving = subprocess.Popen(["docker", "image", "save", *images], stdout=subprocess.PIPE)
        try:
            run(["gzip", "-1"], stdin=saving.stdout, stdout=compressed)
        finally:
            saving.stdout.close()
        if saving.wait() != 0:
            raise RuntimeError("Docker image export failed.")
    (ROOT / "images.tar.gz.partial").replace(ROOT / "images.tar.gz")
    manifest = {"exported_at_utc": datetime.now(timezone.utc).isoformat(), "platform": "linux/amd64",
                "database_snapshot_counts": counts, "source_was_running": True,
                "images": [{"tags": item["RepoTags"], "id": item["Id"]} for item in identities]}
    (ROOT / "manifest.json").write_text(json.dumps(manifest, indent=2) + "\n")
    finalize()
    print("Export complete. Snapshot counts: " + json.dumps(counts), flush=True)


if __name__ == "__main__":
    main()
