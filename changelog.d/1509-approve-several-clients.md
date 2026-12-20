Added
- `bronzewardctl approve` takes several plans, `--cluster <a,b>` or `--all`, shows each plan with its
  self-approval prediction, asks one question and approves them all in one act. `--start` then starts each
  approved plan's apply. The web console has a page, **Approve plans**, that lists the proposed plans of
  the clusters you read, grouped by cluster, and approves the ones you tick in one press, with an option to
  start each apply. A plan whose change cannot be shown is listed and left unticked. Both clients need API
  revision 44 or later. Part of ginsys/bronzeward#1509.
