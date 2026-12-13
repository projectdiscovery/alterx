"""Learn the default word list and siblings.txt from the public Chaos dataset.

Usage: python3 -I scripts/learn_tables.py <chaos_dir> <out_dir> [exclude.txt[.gz] ...]

<chaos_dir> holds one directory per program with its <root>.txt files. Any
program that has a root of a name in an exclude file is skipped, so the recall
benchmark never measures what the tables were trained on. Writes words.tsv
(token, root count) and siblings.txt.
"""
import collections
import gzip
import itertools
import pathlib
import re
import sys

TOKEN = re.compile(r"^[a-z][a-z0-9]{1,23}$")
HEXISH = re.compile(r"^[a-f0-9]{8,}$")
ALPHA = re.compile(r"^[a-z]{2,24}$")
SEPARATOR = re.compile(r"[.-]")
# A pair or token counts once per root and must appear in this many roots, so
# one organisation's naming habits never make it into the tables.
MIN_ROOTS = 3
# Slots filled by more tokens than this are lists of customers or hosts, not
# classes like environments or regions.
MAX_SLOT = 30
MAX_SIBLINGS = 20
# wildcard fills many names in DNS tooling output but is never a host.
NOT_HOSTS = {"wildcard"}


def read_names(path):
    opener = gzip.open if path.suffix == ".gz" else open
    with opener(path, "rt") as fh:
        return [line.strip().lower() for line in fh if line.strip()]


def excluded_roots(paths):
    """Every dot suffix of every excluded name, so root lookups are exact."""
    suffixes = set()
    for path in paths:
        for name in read_names(path):
            labels = name.split(".")
            suffixes.update(".".join(labels[i:]) for i in range(len(labels)))
    return suffixes


def roots(chaos_dir, exclude):
    """Yield (root, prefixes) for every root of every program not excluded."""
    for program in sorted(p for p in chaos_dir.iterdir() if p.is_dir()):
        files = sorted(program.rglob("*.txt"))
        if any(f.stem.lower() in exclude for f in files):
            continue
        for f in files:
            root = f.stem.lower()
            prefixes = set()
            for line in f.read_text(errors="ignore").splitlines():
                name = line.strip().lower().rstrip(".")
                if name.endswith("." + root) and "*" not in name:
                    prefixes.add(name[: -len(root) - 1])
            yield root, prefixes


def tokens(prefix):
    for part in SEPARATOR.split(prefix):
        part = part.rstrip("0123456789")
        if TOKEN.match(part) and not HEXISH.match(part):
            yield part


def slots(prefix):
    """Yield (template, token) for each alphabetic part of a multi-part name."""
    parts = SEPARATOR.split(prefix)
    if len(parts) < 2:
        return
    separators = SEPARATOR.findall(prefix)
    for i, part in enumerate(parts):
        if ALPHA.match(part):
            masked = parts[:i] + ["*"] + parts[i + 1:]
            yield "".join(p + s for p, s in itertools.zip_longest(masked, separators, fillvalue="")), part


def ranked(counter):
    """Most common first, ties by key, so reruns give identical files."""
    return sorted(counter.items(), key=lambda kv: (-kv[1], kv[0]))


def main():
    chaos_dir, out_dir = map(pathlib.Path, sys.argv[1:3])
    exclude = excluded_roots(map(pathlib.Path, sys.argv[3:]))
    word_roots = collections.Counter()
    pair_roots = collections.Counter()
    total = 0
    for _, prefixes in roots(chaos_dir, exclude):
        if not prefixes:
            continue
        total += 1
        word_roots.update({t for p in prefixes for t in tokens(p)})
        by_template = collections.defaultdict(set)
        for prefix in prefixes:
            for template, token in slots(prefix):
                by_template[template].add(token)
        pairs = set()
        for filled in by_template.values():
            if 2 <= len(filled) <= MAX_SLOT:
                pairs.update(itertools.permutations(sorted(filled), 2))
        pair_roots.update(pairs)

    out_dir.mkdir(parents=True, exist_ok=True)
    with (out_dir / "words.tsv").open("w") as fh:
        for token, n in ranked(word_roots):
            if n < MIN_ROOTS:
                break
            if token not in NOT_HOSTS:
                fh.write(f"{token}\t{n}\n")

    siblings = collections.defaultdict(list)
    for (a, b), n in ranked(pair_roots):
        if n < MIN_ROOTS:
            break
        if not NOT_HOSTS & {a, b} and len(siblings[a]) < MAX_SIBLINGS:
            siblings[a].append(b)
    with (out_dir / "siblings.txt").open("w") as fh:
        fh.write("# Label tokens and the tokens that fill the same slot in otherwise identical\n")
        fh.write(f"# names (api-dev, api-prod), most common first. Learned from ~{total:,} root\n")
        fh.write(f"# domains in the public Chaos dataset; a pair counts once per root and needs {MIN_ROOTS}.\n")
        for token in sorted(siblings):
            fh.write(f"{token} {','.join(siblings[token])}\n")
    print(f"roots={total} words={sum(1 for n in word_roots.values() if n >= MIN_ROOTS)} siblings={len(siblings)}", file=sys.stderr)


if __name__ == "__main__":
    main()
