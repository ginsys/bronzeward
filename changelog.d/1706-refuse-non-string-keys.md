Fixed

- A configuration with a mapping key that is not a plain string, such as a pod label `1`, inside a free-form setting
  no longer stops the server when it is imported. The import or the fragment save is refused and names the lines of
  such keys: write each key in quotes and try again. Any other panic of the Talos library now refuses the input or
  the publication instead of stopping the server. Refs ginsys/bronzeward#1706.
