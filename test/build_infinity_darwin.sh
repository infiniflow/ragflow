#!/usr/bin/env bash
# Link two tiny archives with the same Rust runtime object, as in infinity-dev.
# Run: bash test/build_infinity_darwin.sh (no native dependency downloads)
set -e
if [[ "$(uname -s)" != Darwin ]]; then
    echo "SKIP: requires the macOS linker"
    exit 0
fi
source "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/../build.sh"

tmp="$(mktemp -d)"
INFINITY_VERSION="test-${tmp##*/}"
trap 'rm -rf "$tmp" "$PROJECT_ROOT/.cache/infinity-analyzer/$INFINITY_VERSION"' EXIT
INFINITY_DEV_PREFIX="$tmp"
INFINITY_DIR=""
INFINITY_EMBEDDED_LIB=""
mkdir "$tmp/lib" "$tmp/stage"
cd "$tmp"

# Both callers need the personality, but pulling in both copies of std.o
# would define the other symbol twice.
echo 'int shared_std = 1; int rust_eh_personality(void) { return 21; }' | cc -x c -c -o std.o -
for name in analyzer engine; do
    echo "int rust_eh_personality(void); int $name(void) { return rust_eh_personality(); }" |
        cc -x c -c -o "$name.o" -
done
ar rcs lib/librag_analyzer.a analyzer.o std.o
ar rcs lib/libinfinity_embedded.a engine.o std.o

analyzer="$(stage_infinity_analyzer)"
engine="$(_infinity_stage_static_archive "$tmp/lib/libinfinity_embedded.a" "$tmp/stage")"
echo 'int analyzer(void), engine(void); int main(void) { return analyzer() + engine() != 42; }' > main.c
cc main.c "$analyzer" "$engine" -o check
./check

# A custom engine can have a different runtime and must not reuse this analyzer.
INFINITY_DIR="$tmp/checkout"
custom="$(stage_infinity_analyzer)"
test "$custom" != "$analyzer"
nm -g "$custom" | grep -q ' T _infanalyzer_rust_eh_personality$'
echo "PASS: shared runtime links once and custom builds retain a separate personality"
