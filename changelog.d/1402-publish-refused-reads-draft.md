Fixed
- The web console's draft page reads the draft again when Publish is refused because the draft is no longer open (a publication that ended
  after the page read the draft), so the page shows its state at once. Publish is offered again when the progress of an accepted publication
  could not be read, and Adopt stays held after a publication that named no operation. Refs ginsys/bronzeward#1402.
