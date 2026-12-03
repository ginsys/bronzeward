// ginsys/bronzeward#1353, row 5, part 2: the replacement of an identifier inside a record's text value, over the shapes a value can take. An
// identifier is a two or three letter prefix, an underscore and exactly 26 characters of the base32 alphabet (a-z, 2-7), in any case, that is
// not part of a longer word: a letter or digit right before it or right after it makes it part of another word. An underscore, a space, a
// dash, a dot, a slash, a quote or a bracket on either side is a delimiter and stays.

import { describe, expect, test } from "vitest";
import { withoutIdentifiers } from "./record-fields.tsx";
import { THING_NOT_NAMED } from "./words.ts";

const T = "k2pq3rstuvwxyz234567abcdef"; // 26 characters
const X = "<X>"; // what the replacement stands for in this table
const ID = `rel_${T}`;
const shown = (s: string) => s.replaceAll(THING_NOT_NAMED, X);

describe("an identifier in a value is replaced whole, and the text around it stays", () => {
  const replaced: [string, string, string][] = [
    ["lower case", ID, X],
    ["upper case", `REL_${T.toUpperCase()}`, X],
    ["mixed case", `Rel_K2pq3RSTuvwxyz234567ABcdef`, X],
    ["a three letter prefix", `mch_${T}`, X],
    ["a two letter prefix", `cl_${T}`, X],
    ["at the start", `${ID} was published`, `${X} was published`],
    ["at the end", `published ${ID}`, `published ${X}`],
    ["alone", ID, X],
    ["preceded by an underscore", `_${ID}`, `_${X}`],
    ["followed by an underscore", `${ID}_`, `${X}_`],
    ["preceded and followed by an underscore", `_${ID}_`, `_${X}_`],
    ["followed by an underscore and a word", `${ID}_suffix`, `${X}_suffix`],
    ["preceded by a space", `at ${ID}`, `at ${X}`],
    ["preceded by a dash", `x-${ID}`, `x-${X}`],
    ["followed by a dash", `${ID}-x`, `${X}-x`],
    ["preceded by a dot", `a.${ID}`, `a.${X}`],
    ["followed by a dot", `${ID}.`, `${X}.`],
    ["preceded by a slash", `a/${ID}`, `a/${X}`],
    ["followed by a slash", `${ID}/b`, `${X}/b`],
    ["in double quotes", `"${ID}"`, `"${X}"`],
    ["in single quotes", `'${ID}'`, `'${X}'`],
    ["in round brackets", `(${ID})`, `(${X})`],
    ["in square brackets", `[${ID}]`, `[${X}]`],
    ["in curly brackets", `{${ID}}`, `{${X}}`],
    ["followed by a colon and a comma", `${ID}: ${ID},`, `${X}: ${X},`],
    ["in a URL path", `https://host.example/api/v1/releases/${ID}/plans`, `https://host.example/api/v1/releases/${X}/plans`],
    ["in a URL path before a query", `/releases/${ID}?x=1`, `/releases/${X}?x=1`],
    ["twice in one string", `${ID} and mch_${T}`, `${X} and ${X}`],
    ["twice, adjacent", `${ID} ${ID}`, `${X} ${X}`],
    ["in a sentence", `Published release ${ID} for mch_${T}.`, `Published release ${X} for ${X}.`],
  ];
  test.each(replaced)("%s", (_, input, want) => {
    expect(shown(withoutIdentifiers(input))).toBe(want);
    expect(withoutIdentifiers(input)).not.toContain(T);
    expect(withoutIdentifiers(input).toLowerCase()).not.toContain(T);
  });
});

describe("text that is not an identifier is left as it is", () => {
  const kept: [string, string][] = [
    ["a 25 character tail", `rel_${T.slice(0, 25)}`],
    ["a 27 character tail with a letter", `rel_${T}a`],
    ["a 27 character tail with a digit", `rel_${T}7`],
    ["a 26 character tail with a character outside the alphabet", `rel_${T.slice(0, 25)}0`],
    ["a 26 character tail with another", `rel_${T.slice(0, 24)}18`],
    ["preceded by a letter", `x${ID}`],
    ["preceded by a digit", `7${ID}`],
    ["followed by a letter", `${ID}x`],
    ["followed by a digit", `${ID}9`],
    ["a four letter prefix", `rels_${T}`],
    ["a one letter prefix", `r_${T}`],
    ["a word with an underscore", "applied_release"],
    ["a short snake case word", "my_long_value_here"],
    ["a prefix like word with a short tail", "ok_all_good_here_now"],
    ["a setting name", "max_attempts_per_node"],
    ["plain text", "the node did not answer"],
    ["an empty string", ""],
  ];
  test.each(kept)("%s", (_, input) => {
    expect(withoutIdentifiers(input)).toBe(input);
  });
});
