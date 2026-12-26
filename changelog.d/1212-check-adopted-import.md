Added
- `bronzeward check-library` also judges what an adopted machine was imported with, until something is
  applied to it. A fragment can replace a value there that the new Talos library refuses, so the check
  passed although the machine still ran that value. Refs ginsys/bronzeward#1212.
