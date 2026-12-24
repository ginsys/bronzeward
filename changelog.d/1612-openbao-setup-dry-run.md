Changed
- The OpenBao setup script has `--dry-run`, and its guide is for an OpenBao you run yourself: your own
  login, with the rights in `operator-rights.hcl`, and no root token. A read that is refused or gets no
  answer now stops the script, and so the setup Job, which then retries; before, it was taken for
  something not there yet and the script went on to write. Refs ginsys/bronzeward#1612.
