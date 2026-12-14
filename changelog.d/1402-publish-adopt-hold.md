Fixed
- In the web console, "Publish this draft" and "Adopt these machines" stay off on a draft page opened again while a
  publication of the draft is still queued or running: the page reads the server's publications and says why, and
  follows that publication. Two presses of "Adopt these machines" before the page renders again start one adoption, not
  two. Where the publications cannot be read, both buttons are offered and the server's refusal says why a write is not
  taken. Fixes ginsys/bronzeward#1402.
