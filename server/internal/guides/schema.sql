-- Suggested tables for internal/store (a migration), replacing the Service's in-memory maps.
CREATE TABLE guides (
  id        INTEGER PRIMARY KEY,
  owner     INTEGER NOT NULL REFERENCES accounts(id),
  shaper    TEXT NOT NULL,          -- PlayerClass suffix, e.g. WarlockKnight
  role      TEXT NOT NULL,
  vis       TEXT NOT NULL CHECK (vis IN ('private','friends','public')),
  body      TEXT NOT NULL,          -- the validated Guide as JSON (under 2 KB)
  votes     INTEGER NOT NULL DEFAULT 0,
  updated   INTEGER NOT NULL
);
CREATE INDEX guides_list ON guides(shaper, vis, votes DESC);
CREATE TABLE guide_votes (guide INTEGER NOT NULL REFERENCES guides(id) ON DELETE CASCADE, voter INTEGER NOT NULL, dir INTEGER NOT NULL CHECK (dir IN (-1,1)), PRIMARY KEY (guide, voter));
CREATE TABLE guide_favs  (account INTEGER NOT NULL, guide INTEGER NOT NULL REFERENCES guides(id) ON DELETE CASCADE, PRIMARY KEY (account, guide));
CREATE TABLE guide_pins  (account INTEGER NOT NULL, shaper TEXT NOT NULL, guide INTEGER NOT NULL REFERENCES guides(id) ON DELETE CASCADE, PRIMARY KEY (account, shaper));
