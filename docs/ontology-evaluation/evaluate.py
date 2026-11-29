#!/usr/bin/env python3
"""Compare CLI outputs against the frozen small engineering annotations."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import tempfile

ROOT = Path(__file__).resolve().parent
BUDGET = "8"
# Frozen annotation points one line too late. Keep its original bytes and
# target unchanged; correct only the evidence locator before reading output.
CITATION_ERRATA = {("collective-choice-and-rules.md", "agenda", "180"): "179"}


def norm(s):
    return " ".join(s.casefold().split())


def cli(bin_path, root, args, required=True):
    result = subprocess.run([bin_path, *args], cwd=root, capture_output=True,
                            text=True, env={**os.environ, "GLYPH_FORMAT": ""})
    if result.returncode and required:
        raise RuntimeError(result.stderr or result.stdout)
    return result.stdout if result.returncode == 0 else None


def report(bin_path, root, *args, required=True):
    data = cli(bin_path, root, ["ontology", "--limit", BUDGET, "--json", *args], required)
    return json.loads(data) if data is not None else None


def prepare(bin_path, target, files):
    target.mkdir()
    for path in files:
        shutil.copyfile(path, target / path.name)
    cli(bin_path, target, ["init"])
    cli(bin_path, target, ["ontology", "sources", "add", *(p.name for p in files)])


def verify_evidence(root, evidence):
    raw = (root / evidence["path"]).read_bytes().split(b"\n")[evidence["line_start"] - 1]
    return raw[evidence["byte_start"]-1:evidence["byte_end"]-1].decode() == evidence["excerpt"]


def verify_span(root, evidence, span):
    raw = (root / evidence["path"]).read_bytes().split(b"\n")[evidence["line_start"]-1]
    return raw[span["byte_start"]-1:span["byte_end"]-1].decode() == span["text"]


def trusted_hashes(research):
    for line in (ROOT / "frozen.sha256").read_text().splitlines():
        expected, name = line.split()
        if hashlib.sha256((ROOT / name).read_bytes()).hexdigest() != expected:
            raise ValueError("annotation freeze broken: " + name)
    for line in (ROOT / "research.sha256").read_text().splitlines():
        expected, name = line.split()
        if hashlib.sha256((research / Path(name).name).read_bytes()).hexdigest() != expected:
            raise ValueError("research corpus drift: " + name)


def article_trial(bin_path, scratch, research, entries):
    out = []
    for name, expected in entries.items():
        src = research / name
        lines = src.read_text().splitlines()
        for term, line in expected:
            line = CITATION_ERRATA.get((name, term, line), line)
            if norm(term) not in norm(lines[int(line)-1]):
                raise ValueError(f"bad annotation {term} at {name}:{line}")
        root = scratch / src.stem
        prepare(bin_path, root, [src])
        candidates = report(bin_path, root)["article_ontology"]["candidates"]["items"]
        rows = report(bin_path, root, "articles")["articles"]["items"]
        topics = rows[0]["topics"]["items"]
        labels = {norm(x["label"]) for x in candidates}
        topic_labels = {norm(x["label"]) for x in topics}
        wanted = {norm(term) for term, _ in expected}
        navigable, exact, checked = [], 0, 0
        for term in sorted(labels & wanted):
            detail = report(bin_path, root, "show", term, required=False)
            if not detail or not detail.get("detail"):
                continue
            evs = detail["detail"]["evidence"]["items"]
            checked += len(evs)
            exact += sum(verify_evidence(root, e) for e in evs)
            if evs and all(verify_evidence(root, e) for e in evs):
                navigable.append(term)
        out.append(dict(file=name, expected=sorted(wanted),
                        labels=[x["label"] for x in candidates], topics=[x["label"] for x in topics],
                        found=sorted(labels & wanted), topical=sorted(topic_labels & wanted),
                        navigable=navigable, locators=[exact, checked]))
    return out


def relation_trial(bin_path, scratch, output):
    root = scratch / "claims"
    prepare(bin_path, root, list(ROOT.glob("heldout-*.md")))
    overview = report(bin_path, root)["article_ontology"]
    rs = overview.get("relation_candidates", {}).get("items", [])
    for row in rs:
        ev = row["evidence"]
        assert verify_evidence(root, ev)
        assert verify_span(root, ev, row["subject"]) and verify_span(root, ev, row["object"])
    output["relations"] = [(r["evidence"]["path"], r["evidence"]["line_start"], r["kind"],
                            norm(r["subject"]["text"]), norm(r["object"]["text"])) for r in rs]
    output["queries"] = {
        k: report(bin_path, root, "show", k, required=False) for k in
        ("bank", "COS", "access", "denial", "demand", "supply")
    }
    return root


def main():
    p = argparse.ArgumentParser()
    p.add_argument("binary")
    p.add_argument("research", type=Path)
    p.add_argument("output", type=Path)
    p.add_argument("--split", choices=("development", "heldout"), required=True)
    a = p.parse_args()
    binary = str(Path(a.binary).resolve())
    research = a.research.resolve()
    a.output.mkdir(parents=True, exist_ok=True)
    trusted_hashes(research)
    entries = {}
    for line in (ROOT / "cases.txt").read_text().splitlines():
        if line.startswith("#"):
            continue
        split, name, term, n = line.split("|")
        if split == a.split:
            entries.setdefault(name, []).append((term, n))
    with tempfile.TemporaryDirectory(prefix="glyph-ontology-eval-") as temp:
        scratch = Path(temp)
        output = {"budget": int(BUDGET), "split": a.split,
                  "articles": article_trial(binary, scratch, research, entries)}
        if a.split == "development":
            combined = scratch / "combined"
            prepare(binary, combined, [research / name for name in entries])
            overview = report(binary, combined)["article_ontology"]
            output["combined_candidates"] = overview["candidates"]
            output["combined_topics"] = overview["topics"]
            for name, args in [
                ("overview", []), ("classification", ["articles"]),
                ("intervention", ["show", "intervention"]),
            ]:
                text = cli(binary, combined, ["ontology", "--limit", BUDGET, *args], False)
                (a.output / (name + ".txt")).write_text(text or "No resolved candidate.\n")
        else:
            claims = relation_trial(binary, scratch, output)
            for name, args in [("relations", []), ("bank", ["show", "bank"]), ("COS", ["show", "COS"])]:
                text = cli(binary, claims, ["ontology", "--limit", BUDGET, *args], False)
                (a.output / (name + ".txt")).write_text(text or "No resolved candidate.\n")
    (a.output / "results.json").write_text(json.dumps(output, ensure_ascii=False, indent=2) + "\n")
    terms = sum(len(x["expected"]) for x in output["articles"])
    for key in ("found", "topical", "navigable"):
        print(f"{a.split} {key}: {sum(len(x[key]) for x in output['articles'])}/{terms}")


if __name__ == "__main__":
    main()
