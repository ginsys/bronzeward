Changed

- A publication is refused when one text gives a machine a setting in the old form of the Talos
  configuration and another text gives the same setting in a newer document that Talos accepts beside
  it. The machine would not get both as written. The answer names the setting and both texts: take one
  of the two off and publish again. Run `check-library` before the update to see which stored texts
  clash. Network interfaces are not compared yet. Part of ginsys/bronzeward#1705.
