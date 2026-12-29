"""Verify archives, with an optional restore into a disposable database.

The database check uses an already running PostgreSQL container. It never
starts the migrated application or its scheduled jobs.
"""
import argparse
import json
from pathlib import Path
import subprocess
import tarfile
import uuid
from export import file_digest

ROOT = Path(__file__).resolve().parent


def verify(database_container):
    for line in (ROOT / "SHA256SUMS").read_text().splitlines():
        expected, name = line.split("  ", 1)
        path = (ROOT / name).resolve()
        if not path.is_relative_to(ROOT):
            raise ValueError("Checksum path outside migration directory")
        assert file_digest(path) == expected, name
    print("SHA256 checks passed", flush=True)
    for path in sorted((ROOT / "backups").glob("*.tar.gz")):
        with tarfile.open(path, "r|gz") as archive:
            count = 0
            for entry in archive:
                if entry.name.startswith("/") or ".." in Path(entry.name).parts:
                    raise ValueError("Unsafe archive member")
                count += 1
        print(f"{path.name}: {count} entries verified", flush=True)
    # Traverse the complete image archive, checking gzip/tar readability too.
    with tarfile.open(ROOT / "images.tar.gz", "r|gz") as archive:
        count = sum(1 for entry in archive)
    print(f"Docker image archive: {count} entries verified", flush=True)
    if not database_container:
        return
    database = "weknora_verify_" + uuid.uuid4().hex[:12]
    execute = ["docker", "exec", "-i", database_container]
    subprocess.run(execute + ["createdb", "-U", "weknora", "-T", "template0", database], check=True)
    try:
        with (ROOT / "backups/postgres.dump").open("rb") as dump:
            subprocess.run(execute + ["pg_restore", "-U", "weknora", "-d", database,
                                      "--clean", "--if-exists", "--no-owner", "--exit-on-error"], stdin=dump, check=True)
        with (ROOT / "backups/verify-counts.sql").open("rb") as sql:
            subprocess.run(execute + ["psql", "-X", "-v", "ON_ERROR_STOP=1", "-U", "weknora", "-d", database], stdin=sql, check=True)
        print("PostgreSQL restore and snapshot counts verified", flush=True)
    finally:
        # This exact database was created above. Never target the live database.
        subprocess.run(execute + ["dropdb", "-U", "weknora", database], check=True)


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--database-container")
    verify(parser.parse_args().database_container)
