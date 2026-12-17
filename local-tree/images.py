"""Import a docker save archive under private names, preserving existing tags."""
import io
import json
import pathlib
import subprocess
import sys
import shutil
import tarfile

backup = pathlib.Path(sys.argv[1])
names = {
    'wechatopenai/weknora-app:latest': 'app',
    'wechatopenai/weknora-ui:latest': 'ui',
    'wechatopenai/weknora-docreader:latest': 'docreader',
    'golang:1.26-bookworm': 'go',
    'redis:7.0-alpine': 'redis',
    'paradedb/paradedb:v0.25.11-pg17': 'pg',
}
prefix = 'weknora-tree/'
tag = ':snapshot-1216'
images = json.loads((backup / 'docker/containers.json').read_text())
expected = {prefix + names[c['Config']['Image']] + tag: c['Image'] for c in images}


def available():
    for name, digest in expected.items():
        found = subprocess.run(['docker', 'image', 'inspect', '-f', '{{.Id}}', name],
                               capture_output=True, text=True)
        if found.returncode:
            return False
        image_id = found.stdout.strip()
        if image_id == digest:
            continue
        # Docker with containerd reports manifest IDs instead of config IDs.
        if not shutil.which('ctr'):
            return False
        manifest = subprocess.run(['ctr', '-n', 'moby', 'content', 'get', image_id],
                                  capture_output=True)
        if manifest.returncode or json.loads(manifest.stdout)['config']['digest'] != digest:
            return False
    return True


def mapped(old):
    name = old.removeprefix('docker.io/').removeprefix('library/')
    return prefix + names[name] + tag


def rewrite(member, stream):
    data = json.load(stream)
    if member.name == 'manifest.json':
        for image in data:
            image['RepoTags'] = [mapped(t) for t in image['RepoTags']]
    else:
        for desc in data['manifests']:
            attrs = desc['annotations']
            renamed = mapped(attrs['io.containerd.image.name'])
            attrs['io.containerd.image.name'] = 'docker.io/' + renamed
            attrs['org.opencontainers.image.ref.name'] = renamed.split(':')[-1]
    raw = json.dumps(data).encode()
    member.size = len(raw)
    return io.BytesIO(raw)


if not available():
    print('Importing local snapshot images...', flush=True)
    with subprocess.Popen(['docker', 'image', 'load'], stdin=subprocess.PIPE) as load:
        with tarfile.open(backup / 'docker/images.tar.gz', 'r|gz', bufsize=1024**2) as src, \
                tarfile.open(fileobj=load.stdin, mode='w|', bufsize=1024**2) as dest:
            for entry in src:
                stream = src.extractfile(entry) if entry.isfile() else None
                if entry.name in ('manifest.json', 'index.json'):
                    stream = rewrite(entry, stream)
                dest.addfile(entry, stream)
        load.stdin.close()
        if load.wait() or not available():
            raise SystemExit('Snapshot image identity check failed')
print('Verified all six snapshot images.')
