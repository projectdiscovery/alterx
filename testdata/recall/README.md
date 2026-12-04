`chaos.txt.gz` holds 2,474 names from 20 root domains in the public [Chaos](https://chaos.projectdiscovery.io) dataset (2026-12-01): programs with 60 to 400 names, roots with 40 to 600 valid names, the first 20 by SHA-256 of the root. It stays fixed so recall numbers are comparable across changes.

`holdout.txt.gz` holds 13,859 names from 100 more root domains picked the same way from the 2026-12-02 dataset, skipping the roots above. It is never used for tuning, only to confirm a gain.

Each set has its own `<set>.baseline.json`; a set without one only reports.
