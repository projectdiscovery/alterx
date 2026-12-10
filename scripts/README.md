# Learned tables

`learn_tables.py` builds the default `word` list in `permutations.yaml` and `siblings.txt` from the public [Chaos](https://chaos.projectdiscovery.io) dataset. It uses only the Python standard library.

```bash
mkdir -p chaos/zip chaos/raw
curl -s https://chaos-data.projectdiscovery.io/index.json | python3 -c 'import json,sys; [print(p["URL"]) for p in json.load(sys.stdin)]' \
  | xargs -P 4 -n 1 curl -s -O --output-dir chaos/zip
for z in chaos/zip/*.zip; do unzip -qo "$z" -d "chaos/raw/$(basename "$z" .zip)"; done
python3 -I scripts/learn_tables.py chaos/raw out testdata/recall/*.txt.gz
```

Passing the recall sets skips every program that owns one of their roots, so the benchmark never scores names the tables were trained on. Copy the top 100 tokens of `out/words.tsv` into the `word` payload in order, the top 3,000 into `labels.txt` between its header and the single letters, and `out/siblings.txt` over `siblings.txt`, then check the recall benchmark on both sets before committing.
