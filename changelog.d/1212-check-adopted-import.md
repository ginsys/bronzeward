Added
- `bronzeward check-library` also judges what an adopted machine was imported with, until something is
  applied to it. A fragment can replace a value there that the new Talos library refuses, and the new
  server then could not read that machine. Refs ginsys/bronzeward#1212.
