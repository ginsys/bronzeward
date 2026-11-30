Fixed
- `cluster onboard` sends no further write once any answer of the run showed another epoch, also
  where a later answer showed the first one again, and `context add --from` on a file with no
  audience now names the flags to give by hand instead of `--from`. Refs ginsys/bronzeward#1247.
