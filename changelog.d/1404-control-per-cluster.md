Fixed
- The web console now judges each control on the cluster of its object. A person who holds a role on
  one cluster only sees the controls of that cluster enabled; on another cluster, and for an act
  that needs the role on the whole installation (writing the shared library, entering a cluster), the
  control is disabled with the role that may press it. Until now a role held on any cluster enabled
  the control everywhere, and the server refused the act on another cluster when the person lacks the
  needed role there. A control with no cluster yet (a list's entry button) is still offered for a
  role held on any cluster, and a form that chooses its cluster follows the one chosen. Fixes
  ginsys/bronzeward#1404.
