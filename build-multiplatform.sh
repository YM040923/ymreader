#!/usr/bin/env bash
set -euo pipefail

if [[ $# -ne 2 || $1 != 'ghcr.io/ym040923/ymreader' || ! $2 =~ ^v?([0-9]+\.[0-9]+\.[0-9]+)$ ]]; then
    printf '%s\n' 'Usage: ./build-multiplatform.sh ghcr.io/ym040923/ymreader vX.Y.Z' >&2
    printf '%s\n' 'Publishes the specified stable version only. For a local build use docker compose up -d --build.' >&2
    exit 2
fi
version=${BASH_REMATCH[1]}
cd "$(dirname "$0")"
exec make docker-multiarch YMREADER_VERSION="$version"
