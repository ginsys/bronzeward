Changed
- When a machine answers and this server's Talos library cannot load its configuration, the failed import, the machine
  page and `bronzewardctl machine show` now say so, and say to repair the configuration with `talosctl` or to run a
  release whose library loads it. Before, they showed only a code or that the machine could not be read. Refs ginsys/bronzeward#1212.
