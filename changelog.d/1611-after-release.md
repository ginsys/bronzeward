Fixed
- The install page's commands to verify a release work: `gh attestation verify` needs
  `--signer-workflow`, and the release check now refuses an edited, renamed or removed released
  migration. Refs ginsys/bronzeward#1611.
