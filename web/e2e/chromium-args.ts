// The arguments every Chrome and Edge session of the harness starts with. The basic password store keeps the
// browser's own keys in its profile: left to itself, Chrome on a KDE desktop keeps them in KWallet and a local
// run asks the person at the desktop to unlock it (ginsys/bronzeward#1438).
export function chromiumArgs(headless: boolean): string[] {
  return ["--password-store=basic", ...(headless ? ["--headless=new"] : [])];
}
