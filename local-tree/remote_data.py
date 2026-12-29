"""Connect local Go to the existing remote WeKnora deployment via an SSH master."""
import ipaddress
import json
import os
from pathlib import Path
import re
import shlex
import shutil
import socket
import subprocess
import sys

CACHE = Path.home() / ".cache/weknora-tree-dev"
FILES = CACHE / "remote-files"
PORTS = {"postgres": 5432, "redis": 6379, "docreader": 50051, "word-converter": 8081}


def output(*args):
    return subprocess.check_output(args, text=True, timeout=25, stdin=subprocess.DEVNULL).strip()


def unique(items, name):
    items = list(items)
    if len(items) != 1:
        raise SystemExit(f"Expected one {name}, found {len(items)}. Refusing to guess.")
    return items[0]


def frontend(containers, port):
    return unique((c for c in containers if any(
        b["HostPort"] == str(port)
        for bindings in c["NetworkSettings"]["Ports"].values() for b in bindings or []
    )), f"frontend publishing {port}")


def discover(containers, project):
    def service(name):
        return unique((c for c in containers if
                       c["Config"]["Labels"].get("com.docker.compose.project") == project
                       and c["Config"]["Labels"].get("com.docker.compose.service") == name), name)
    app = service("app")
    def mount(dest):
        return unique((m["Source"] for m in app["Mounts"]
                       if m["Type"] == "bind" and m["Destination"] == dest), dest)
    targets = {}
    for name, port in PORTS.items():
        networks = service(name)["NetworkSettings"]["Networks"]
        shared = networks.keys() & app["NetworkSettings"]["Networks"].keys()
        ip = ipaddress.IPv4Address(networks[unique(shared, name + " network")]["IPAddress"])
        if not ip.is_private or ip.is_loopback:
            raise SystemExit("Expected a private remote Docker network")
        targets[name] = f"{ip}:{port}"
    return targets, mount("/data/files"), mount("/run/docreader-auth"), app


def check_settings(app):
    remote = dict(v.split("=", 1) for v in app["Config"]["Env"] if "=" in v)
    local = dict(v.split("=", 1) for v in Path(".private/app.env").read_text().splitlines()
                 if v and not v.startswith("#") and "=" in v)
    expected = dict(DB_DRIVER="postgres", DB_NAME="weknora", DB_USER="weknora",
                    DB_HOST="postgres", DB_PORT="5432", REDIS_ADDR="redis:6379",
                    REDIS_DB="0", STORAGE_TYPE="local", LOCAL_STORAGE_BASE_DIR="/data/files")
    for key in ("DB_PASSWORD", "REDIS_USERNAME", "REDIS_PASSWORD", "JWT_SECRET"):
        expected[key] = local.get(key, "")
    mismatch = [key for key, val in expected.items() if remote.get(key, "") != val]
    if mismatch:
        raise SystemExit("Connection settings differ from the snapshot: " + ", ".join(mismatch))


def mount_files(host, path):
    source = f"{host}:{path}"
    FILES.mkdir(mode=0o700, parents=True, exist_ok=True)
    if os.path.ismount(FILES):
        if output("findmnt", "-rn", "-M", str(FILES), "-o", "SOURCE") != source:
            raise SystemExit("Unexpected remote-files mount")
    else:
        if any(FILES.iterdir()):
            raise SystemExit("Refusing to cover a nonempty local directory")
        sshfs = shutil.which("sshfs") or str(Path.home()/".local/share/weknora-tree/sshfs/usr/bin/sshfs")
        output(sshfs, source, str(FILES), "-o",
               "BatchMode=yes,reconnect,ServerAliveInterval=15,dir_cache=no,nodev,nosuid,noexec")
    if not os.path.ismount(FILES):
        raise SystemExit("Remote files not mounted")


def forward(host, bridge, targets):
    # Bind only on the internal Docker bridge. All listeners belong to the
    # interactive master, so disconnecting that session also removes them.
    state = CACHE / "remote-forwards.json"
    previous = json.loads(state.read_text()) if state.exists() else {}
    for port, target in enumerate(targets.values(), 29631):
        spec = f"{bridge}:{port}:{target}"
        key = str(port)
        with socket.socket() as probe:
            try:
                probe.bind((bridge, port))
            except OSError:
                active = output("ss", "-Hlnpt", "sport", "=", f":{port}")
                if previous.get(key) != spec or f"pid={master_pid(host)}," not in active:
                    raise SystemExit(f"Port {port} is busy or the remote container changed. Reconnect SSH.")
            else:
                probe.close()
                output("ssh", "-O", "forward", "-L", spec, host)
                previous[key] = spec
                state.write_text(json.dumps(previous))
        with socket.create_connection((bridge, port), timeout=5):
            pass


def master_pid(host):
    status = subprocess.run(["ssh", "-O", "check", host], capture_output=True, text=True)
    match = re.search(r"pid=(\d+)", status.stderr)
    if status.returncode or not match:
        raise SystemExit(f"Open a separate PowerShell and keep this connected: wsl.exe -d Ubuntu-22.04 --exec ssh {host}")
    return match[1]


def main(mode):
    context = os.environ["WK_DATA_CONTEXT"]
    bridge = str(ipaddress.IPv4Address(os.environ["WK_BRIDGE"]))
    endpoint = output("docker", "context", "inspect", context, "--format", "{{.Endpoints.docker.Host}}")
    if endpoint != "ssh://" + context:
        raise SystemExit("Expected Docker context and SSH alias to match")
    master_pid(context)
    docker = ["docker", "--context", context]
    ids = output(*docker, "ps", "-q", "--filter", "label=com.docker.compose.service=ui9663").split()
    if not ids:
        raise SystemExit("No running ui9663 service visible to this Docker account")
    uis = json.loads(output(*docker, "inspect", *ids))
    ui = frontend(uis, 9669)
    project = ui["Config"]["Labels"]["com.docker.compose.project"]
    ids = output(*docker, "ps", "-q", "--filter", "label=com.docker.compose.project=" + project).split()
    targets, files, auth, app = discover(json.loads(output(*docker, "inspect", *ids)), project)
    check_settings(app)
    # Check access without modifying any original document. Never display token contents.
    ssh = ["ssh", "-o", "BatchMode=yes", context]
    digest = output(*ssh, "sha256sum < " + shlex.quote(auth + "/token")).split()[0]
    local_auth = output("docker", "volume", "inspect", "weknora-tree-auth", "--format", "{{.Mountpoint}}")
    if digest != output("sha256sum", local_auth + "/token").split()[0]:
        raise SystemExit("DocReader authentication differs from the local snapshot")
    # Verify all four endpoints from the server before accepting any local connections.
    probe = "import socket,sys; [socket.create_connection((h,int(p)),4).close() for h,p in (v.split(':') for v in sys.argv[1:])]"
    output(*ssh, shlex.join(["python3", "-c", probe, *targets.values()]))
    print(f"Remote project {project}: settings, DocReader token and four ports verified.", flush=True)
    check = "test -d {0} && test -r {0} && test -x {0} && test -w {0}".format(shlex.quote(files))
    if subprocess.run([*ssh, check], stdin=subprocess.DEVNULL, timeout=15).returncode:
        raise SystemExit(f"Remote SSH account needs read, write and directory access to {files}. No backend started.")
    print("Remote document directory access verified.")
    if mode == "connect":
        mount_files(context, files)
        forward(context, bridge, targets)
        print("Using live remote data, including the shared Redis task queue.")


if __name__ == "__main__":
    try:
        main(sys.argv[1])
    except (OSError, subprocess.SubprocessError, KeyError, ValueError) as exc:
        sys.exit(f"Remote Docker check failed: {exc}")
