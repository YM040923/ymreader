#!/bin/bash
set -euo pipefail
umask 077

root=$(CDPATH= cd -P -- "$(dirname -- "$0")/.." && pwd)
mode=${1:?choose export, package or check}
arch=${ARCH:?set amd64 or arm64}
tag=${TAG:?set the release tag}
case "$arch" in
    amd64) platform=x86; fpk_arch=x86_64;;
    arm64) platform=arm; fpk_arch=arm64;;
    *) printf 'Unsupported architecture: %s\n' "$arch" >&2; exit 1;;
esac
[[ "$tag" =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-(alpha|beta|rc)\.[1-9][0-9]*)?$ ]]
version=${tag#v}
runner_temp=${RUNNER_TEMP:?set the packaging work directory}
dist="$root/dist/server"
temp="$runner_temp/ymreader-$arch"
mkdir -p "$dist" "$temp"
image="ymreader:$tag"
archive="$runner_temp/container/nowen-reader-image.tar"

case "$mode" in
    export)
        test -f "$archive"
        (cd "$runner_temp/container" && sha256sum -c container-SHA256SUMS)
        single="$temp/ymreader-image.tar"
        skopeo --override-os linux --override-arch "$arch" copy \
            "oci-archive:$archive" \
            "docker-archive:$single:$image"
        docker load --input "$single"
        actual=$(docker image inspect --format '{{.Architecture}}' "$image")
        test "$actual" = "$arch"
        docker image inspect "$image" --format '{{json .Config.Labels}}' | python3 -c 'import json,sys; labels=json.load(sys.stdin); assert labels["org.opencontainers.image.version"] == sys.argv[1] and labels["org.opencontainers.image.revision"] == sys.argv[2]' "$tag" "${COMMIT:?set release commit}"
        container=$(docker create --network none --pull=never "$image")
        trap 'docker rm -fv "$container" >/dev/null' EXIT
        docker export --output "$temp/rootfs.tar" "$container"
        docker start "$container" >/dev/null
        timeout 60 docker exec "$container" sh -ec 'until wget -qO /tmp/health.json http://127.0.0.1:3000/api/health; do sleep 1; done; cat /tmp/health.json' |
            jq -e --arg tag "$tag" --arg arch "$arch" '.status == "ok" and .version == $tag and .runtime.arch == $arch' >/dev/null
        docker stop "$container" >/dev/null
        docker rm -v "$container" >/dev/null
        trap - EXIT
        gzip -n -6 -c "$single" > "$dist/ymreader-$tag-linux-$arch.tar.gz"
        ;;
    package)
        test -s "$temp/rootfs.tar"
        fnpack="$runner_temp/fnpack-1.3.4"
        args=(--fnpack "$fnpack" --out "$dist" --version "$version" --rootfs "$temp/rootfs.tar" --platform "$platform")
        keyfile= certfile=
        if [[ "${SIGN_FPK:-false}" == true ]]; then
            : "${FNOS_KEY:?missing configured fnOS signing key}" "${FNOS_CERT:?missing configured fnOS signing certificate}"
            keyfile="$runner_temp/fnos.key"
            certfile="$runner_temp/fnos.crt"
            trap 'rm -f -- "$keyfile" "$certfile"' EXIT
            printf '%s' "$FNOS_KEY" | base64 --decode > "$keyfile"
            printf '%s' "$FNOS_CERT" | base64 --decode > "$certfile"
            chmod 0600 "$keyfile" "$certfile"
            unset FNOS_KEY FNOS_CERT
            args+=(--key "$keyfile" --cert "$certfile")
        else
            args+=(--nosign)
        fi
        python3 "$root/scripts/fpk/build-fpk.py" "${args[@]}"
        if [[ -n "$keyfile" ]]; then
            rm -f -- "$keyfile" "$certfile"
            trap - EXIT
        fi
        ;;
    check)
        image_file="$dist/ymreader-$tag-linux-$arch.tar.gz"
        stem="ymreader-native-$tag-$fpk_arch"
        if [[ "${SIGN_FPK:-false}" != true ]]; then stem+="-unsigned"; fi
        package="$dist/$stem.fpk"
        test -s "$image_file" && test -s "$package"
        gzip -t "$image_file"
        (cd "$dist" && sha256sum -c "$stem-SHA256SUMS")
        python3 "$root/scripts/fpk/native/smoke.py" "$package" "$tag" "$arch"
        files=("${image_file##*/}")
        if [[ "${SIGN_FPK:-false}" == true ]]; then files+=("$stem.fpk"); fi
        (cd "$dist" && sha256sum "${files[@]}" > "$arch-SHA256SUMS")
        ;;
    *) printf 'Unsupported packaging phase: %s\n' "$mode" >&2; exit 1;;
esac
