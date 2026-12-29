Fixed
- Thinning an import base that holds an empty document no longer stores a text that cannot be read
  back, and a removal that leaves only empty documents is refused. A thinned text that is already
  stored wrong is repaired by thinning again in that draft. Fixes ginsys/bronzeward#1780.
