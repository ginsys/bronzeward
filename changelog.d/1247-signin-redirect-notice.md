Fixed
- In the web console, a sign-in that has to be renewed while an editor holds unsaved text no longer
  starts a redirect into the browser's leave dialog. The page says so, names the editor and sends
  nothing until you press **Sign in again**. A redirect that the leave dialog stopped no longer
  leaves its stored sign-in entry behind once you use the page again. Refs ginsys/bronzeward#1247.
