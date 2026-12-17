Added
- The server can propose fragments for the settings that a cluster's imported machines repeat
  (`GET /clusters/{id}/proposals`, API revision 39), each with the check's verdict for every machine
  it would cover, and a `warden` can accept proposals into an empty draft in one request
  (`POST /drafts/{id}/proposal-acceptances`). Nothing changes until the draft is published, planned
  and approved; no key is opened and no field marked secret moves. The CLI and web clients follow.
  Refs ginsys/bronzeward#1385.
