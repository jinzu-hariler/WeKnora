#!/usr/bin/env bash
# Build the current checkout without stopping the running 9663 backend.
set -euo pipefail
cd "$(dirname "$0")/.."
export PATH="/usr/local/go/bin:$PATH"
export GOMAXPROCS=2 GOMEMLIMIT=1250MiB

# The offline WSL installation keeps GCC 11 headers and AnyDoc outside Git.
tools="$HOME/.local/share/weknora-tree/toolchain"
if [[ -d "$tools" ]]; then
    export LIBRARY_PATH="$tools/lib"
    export C_INCLUDE_PATH="$tools/include"
    export CPLUS_INCLUDE_PATH="$tools/cxx/usr/include/c++/11:$tools/cxx/usr/include/x86_64-linux-gnu/c++/11:$tools/include:/usr/lib/gcc/x86_64-linux-gnu/11/include"
    export CXX="$tools/cxx/usr/bin/g++-11"
    export COMPILER_PATH="$tools/cxx/usr/lib/gcc/x86_64-linux-gnu/11:/usr/lib/gcc/x86_64-linux-gnu/11"
    export PATH="$tools/cxx/usr/bin:$PATH"
fi

out="$HOME/.cache/weknora-tree-dev"
mkdir -p "$out"
echo "Building ./cmd/server with AnyDoc from $PWD ..."
go build -mod=readonly -buildvcs=false -tags anydoc \
    -ldflags="-extld=/usr/bin/gcc -extldflags=-Wl,--no-keep-memory -X google.golang.org/protobuf/reflect/protoregistry.conflictPolicy=warn" \
    -o "$out/WeKnora.next" ./cmd/server
# Replace the inode only after a successful link. The old container keeps its mount.
chmod 755 "$out/WeKnora.next"
mv -f "$out/WeKnora.next" "$out/WeKnora"
