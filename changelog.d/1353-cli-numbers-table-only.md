Fixed
- `fragment adoptions` and `draft impact` read a revision body for each revision they name only for the table, where the number is printed: `-o json` and `-o yaml` print the answer as served and read nothing more. The answer of `fragment set` says "saved in draft <draft> as <revision> (revision n); draft revision m" with one pair of parentheses. Refs ginsys/bronzeward#1353.
