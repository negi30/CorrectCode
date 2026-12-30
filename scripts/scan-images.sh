#!/usr/bin/env bash
# Scans all 5 images with Trivy, writes one report each, and fails if any image has
# a CRITICAL hole that already has a fix.  Usage: scan-images.sh <report-folder>
set -uo pipefail
out=${1:-reports}; mkdir -p "$out"; bad=0
for img in isolated-code-judge-{api,nginx,log-shipper} judge-sandbox-{python,cpp}; do
  f="$out/trivy-$img.txt"
  trivy image --quiet --scanners vuln --severity HIGH,CRITICAL --ignore-unfixed --format table "$img:latest" > "$f" || { echo "scan of $img did not finish"; echo "SCAN FAILED" >> "$f"; bad=1; continue; }
  if ! trivy image --quiet --scanners vuln --severity CRITICAL --ignore-unfixed --exit-code 1 "$img:latest" > /dev/null; then
    echo "CRITICAL found in $img:"; cat "$f"; bad=1
  else echo "$img: no fixable CRITICAL"; fi
done
exit "$bad"
