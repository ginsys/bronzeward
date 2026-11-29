Added
- An automation token that holds `author` and the `inventory` permission can now discover a cluster
  from a first key, record clusters and machines, and replace a machine's Talos endpoint and name
  through the API: `POST /discoveries`, `/clusters`, `/machines`, `/machines/{id}/talos-endpoints` and
  `/machines/{id}/names` are no longer human only. A token without the permission is refused `403`,
  and the answer names the missing permission, which `bronzewardctl` prints. A person with `author`
  is unchanged; the first key, import, approval and recovery stay people's. The server dials any
  address a request names, as it does for a signed-in author. API revision 21. Refs
  ginsys/bronzeward#1223.
