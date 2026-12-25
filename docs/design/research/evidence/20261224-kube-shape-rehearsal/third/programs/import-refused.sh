#!/bin/bash
# Keep the refused import of a control plane's configuration, from the output of that first run.
set -euo pipefail
E=REPO/docs/design/research/evidence/20261224-kube-shape-rehearsal/third
O=LAB/import-refused-run.output
{
  echo "An import of a control plane's configuration, with no first key for its cluster: what its stream showed."
  grep -E '^(import |[0-9:]{8} |afterwards: )' "$O" | sed 's/rehearsal/rehearsal/g'
} | tee "$E/import-refused.txt"
