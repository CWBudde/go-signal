#!/usr/bin/env bash
# Run only compiled helpers under strace. No Java runtime or live account.
set -euo pipefail
cd "$(dirname "$0")/.."
work=$(mktemp -d /tmp/go-signal-converter.XXXXXXXX)
trap 'rm -rf "$work"' EXIT
command -v strace >/dev/null
CGO_ENABLED=1 go test -race -c -o "$work/native" ./internal/signal/accountimport
CGO_ENABLED=0 go test -tags libsignal_go -c -o "$work/pure" ./internal/signal/accountimport
cd internal/signal/accountimport
run_step() {
 local backend=$1 action=$2
 GOSIGNAL_CONVERTER_ACTION="$action" "$work/$backend" -test.run '^TestAccountImportConverterBackendStep$' -test.v >"$work/step" 2>&1 || { cat "$work/step"; exit 1; }
 grep -q '^--- PASS: TestAccountImportConverterBackendStep ' "$work/step"
 echo "$backend $action passed for 12 scenarios"
}
for first in native pure; do
 for mode in success refusal; do
  GOSIGNAL_CONVERTER_TRACE=$mode strace -f -e trace=execve,socket,connect -o "$work/trace" "$work/$first" -test.run '^TestAccountImportOfflineProcess$' -test.v >"$work/log" 2>&1 || { cat "$work/log"; exit 1; }
  grep -q '^--- PASS: TestAccountImportOfflineProcess ' "$work/log"
  grep -q 'execve(' "$work/trace"
  if grep -E 'AF_INET6?' "$work/trace"; then exit 1; fi
  echo "$first $mode trace passed"
 done
 second=native
 if [[ $first == native ]];then second=pure;fi
 export GOSIGNAL_CONVERTER_DIR="$work/$first-start"
 run_step "$first" import
 run_step "$second" verify
 run_step "$first" advance
 run_step "$second" advance
done
