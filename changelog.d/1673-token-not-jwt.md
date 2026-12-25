Fixed
- A sign-in refused because the identity provider gave an access token without a signed JWT's three
  dot-separated parts now says so in `bronzewardctl` and the web console, and no longer asks you to
  sign in again. Fixes ginsys/bronzeward#1673.
