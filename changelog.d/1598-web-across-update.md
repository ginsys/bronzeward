Changed
- The web files of a release include the previous release's, so a page that is already open keeps
  working during an update; a missing file under `/assets/` answers `404`, and a page whose file does
  not load reloads up to three times, then says so. A host other than the shipped `Caddyfile` needs
  the same `404` rule. Refs ginsys/bronzeward#1598.
