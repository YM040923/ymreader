#!/bin/bash
set -euo pipefail

case "$(uname -m)" in
    x86_64)
        filename=fnpack-1.3.4-linux-amd64
        expected=f1c8579c161b4dea79cbe193343a32a52b238a77312c73ade7672880408a0269
        ;;
    aarch64|arm64)
        filename=fnpack-1.3.4-linux-arm
        expected=443a8020576e415f753f1e9ef672ab168b00c9de8530f50d25fd8707797190ce
        ;;
    *) printf 'Unsupported fnpack host: %s\n' "$(uname -m)" >&2; exit 1 ;;
esac

output=${1:?pass a temporary destination}
mkdir -p "$(dirname "$output")"
curl --fail --location --silent --show-error --retry 2 --max-time 90 \
    "https://static2.fnnas.com/fnpack/$filename" -o "$output"
printf '%s  %s\n' "$expected" "$output" | sha256sum --check --status
chmod 0755 "$output"
"$output" --help >/dev/null
