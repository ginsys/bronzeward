Changed
- The specification now says a fragment revision records no Talos contract: the cluster that composes it supplies one,
  so a shared revision adopted by clusters on different minors is judged once per adopter, at its publication. A lab
  comparison of the secret-field lists of v1.14.7 and v1.15.0-rc.0 found no field lost. Refs ginsys/bronzeward#1212.
