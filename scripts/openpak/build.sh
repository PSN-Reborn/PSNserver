#!/bin/sh
set -eu

if [ "$#" -ne 2 ]; then
    echo "usage: sh scripts/openpak/build.sh <checkout-directory> <output-directory>" >&2
    exit 2
fi

patch_dir=$(cd "$(dirname "$0")" && pwd)
mkdir -p "$1" "$2"
checkout_dir=$(cd "$1" && pwd)
output_dir=$(cd "$2" && pwd)

build() (
    repo=$1
    revision=$2
    package=$3
    source=$checkout_dir/$repo
    git init -q "$source"
    cd "$source"
    git fetch -q --depth=1 "https://github.com/openpak/$repo.git" "$revision"
    git switch -q --detach FETCH_HEAD
    if [ -f "$patch_dir/$repo.patch" ]; then
        if ! git apply --reverse --check "$patch_dir/$repo.patch" 2>/dev/null; then
            git apply "$patch_dir/$repo.patch"
        fi
        cp "$patch_dir/reborn.go.in" vendor/openpak/np-common/coreclient/reborn.go
    fi
    go build -trimpath -o "$output_dir/$repo" "$package"
)

build matchmaking 44e293add2a5b8ffa5b4dc8540517be71631b3dc ./cmd/matchmaking
build leaderboards 7a29114ddc8ae2f1b7a871e9942dde20023064ac ./cmd/leaderboards
build np-matching2 88c10fd4c4471d61b3c4adfe85b21d5ca3909e31 ./cmd/np-matching2
build np-score fc984469d4d3c9bc05d038eb9df090be6ed901c5 .
