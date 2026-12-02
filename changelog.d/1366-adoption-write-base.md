Fixed
- A save written from an older reading of a shared name no longer adopts or edits over a newer adoption. An adoption
  entry, an adoption removal, a detachment and a shared edit now name the revision the cluster's adoption held when
  their author read it (`adoptedRevision`, `bronzewardctl --following`; the web pages send the revision they show) and
  are refused when that is no longer the one the cluster follows. API revision 30, which both clients need: a client
  that names no revision can no longer write over an adoption another publication moved. Refs ginsys/bronzeward#1366.
