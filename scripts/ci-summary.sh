#!/usr/bin/env bash
# Turns the test and scan reports into Markdown for the GitHub run page.
dir=${1:-reports}
echo "## End-to-end tests"
if [ -f "$dir/tests.txt" ]; then
  echo "**$(grep '^Passed:' "$dir/tests.txt" || echo 'The tests did not finish')**"
  echo; echo '<details><summary>All checks</summary>'; echo
  grep -E '▶|✅|❌' "$dir/tests.txt" | sed -E 's/^▶ (.*)/\n**\1**\n/; s/^ +(✅|❌)/- \1/'
  echo; echo '</details>'
else echo "The tests did not run."; fi
echo; echo "## Security scan (Trivy, holes that have a fix)"
echo "| Image | Critical | High |"; echo "|---|---|---|"
shopt -s nullglob
for f in "$dir"/trivy-*.txt; do
  name=$(basename "$f" .txt); c="did not finish"; h="did not finish"
  if ! grep -q "SCAN FAILED" "$f"; then
    c=$(grep -oE 'CRITICAL: [0-9]+' "$f" | awk '{s+=$2} END {print s+0}')
    h=$(grep -oE 'HIGH: [0-9]+' "$f" | awk '{s+=$2} END {print s+0}')
  fi
  echo "| ${name#trivy-} | $c | $h |"
done
