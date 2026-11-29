#!/usr/bin/env python3
"""Run both registration modes against a frozen term-correction corpus."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile

ROOT = Path(__file__).resolve().parent


def norm(s):
    return " ".join(s.casefold().split())


def verify(root, filename):
    for line in (ROOT / filename).read_text().splitlines():
        digest, path = line.split()
        if hashlib.sha256((root / path).read_bytes()).hexdigest() != digest:
            raise ValueError(f"Frozen file drift: {path}")


def command(binary, cwd, *args, optional=False):
    p = subprocess.run([binary, *args], cwd=cwd, capture_output=True,
                       env={**os.environ, "GLYPH_FORMAT": ""}, text=True)
    if p.returncode:
        if optional and "unknown ontology concept" in (p.stdout+p.stderr):
            return None
        raise RuntimeError(p.stderr or p.stdout)
    return p.stdout


def report(binary, cwd, *args, limit=50, offset=0, optional=False):
    out = command(binary, cwd, "ontology", "--json", "--limit", str(limit),
                  "--offset", str(offset), *args, optional=optional)
    return json.loads(out) if out is not None else None


def prepare(binary, research, project, paths):
    project.mkdir()
    for p in paths:
        f = project / p
        f.parent.mkdir(exist_ok=True, parents=True)
        shutil.copyfile(research / p, f)
    command(binary, project, "init")
    command(binary, project, "ontology", "sources", "add", *paths)


def exact_evidence(project, e):
    lines = (project / e["path"]).read_bytes().split(b"\n")
    assert e["line_start"] == e["line_end"], e
    exact = lines[e["line_start"]-1][e["byte_start"]-1:e["byte_end"]-1].decode()
    if exact != e["excerpt"]:
        raise ValueError(f"Wrong exact range: {e}")
    return exact


def full_candidates(binary, project):
    entries = []
    for offset in range(0, 150, 50):
        page = report(binary, project, offset=offset)["article_ontology"]["candidates"]
        for pin in page["items"]:
            detail = report(binary, project, "show", pin["id"])["detail"]
            proof = detail["evidence"]["items"]
            for e in proof:
                exact_evidence(project, e)
            entries.append(dict(pin, evidence=proof))
        if len(entries) == page["total"]:
            return entries
    raise RuntimeError("Unexpected retained index size")


def outcome(entries, path, term, cap):
    for i, c in enumerate(entries[:cap], 1):
        if norm(c["label"]) == norm(term) and any(e["path"] == path for e in c["evidence"]):
            return i
    return None


def summarize(entries, cases):
    out = {}
    for cap in (8, 15, len(entries)):
        results = []
        for f in cases:
            for a in f["terms"]:
                path, term = f["path"], a["term"]
                exact = outcome(entries, path, term, cap)
                opts = [outcome(entries, path, v, cap) for v in a["variants"]]
                incl = min([x for x in [exact, *opts] if x is not None], default=None)
                results.append([path, term, exact, incl])
        key = "full" if cap == len(entries) else str(cap)
        out[key] = dict(exact=sum(x[2] is not None for x in results),
                        inclusive=sum(x[3] is not None for x in results),
                        total=len(results), terms=results)
    return out


def qualifier(binary, project, q):
    res = report(binary, project, "show", q["query"], optional=True)
    if res is None or not res.get("detail"):
        return {"present":False}
    for row in res["detail"].get("qualified_rows", {}).get("items", []):
        e = row["evidence"]
        if e["path"] != q["path"] or e["line_start"] != q["row_line"]:
            continue
        col = row["columns"][q["column"]-1]
        header = exact_evidence(project, col["header"])
        cell = exact_evidence(project, col["cell"])
        matched = (col["header"]["line_start"] == q["header_line"]
                   and header.strip() == q["header"] and q["cell_contains"] in cell)
        return {"present":matched, "row": e, "column":col}
    return {"present":False}


def main():
    p=argparse.ArgumentParser()
    p.add_argument("binary",type=Path)
    p.add_argument("research",type=Path)
    p.add_argument("output",type=Path)
    a=p.parse_args()
    binary=str(a.binary.resolve())
    verify(ROOT, "frozen.sha256")
    verify(a.research, "research.sha256")
    frozen=json.loads((ROOT/"cases.json").read_text())
    files=frozen["files"]
    for f in files:
        lines=(a.research/f["path"]).read_text().splitlines()
        for term in f["terms"]:
            assert norm(term["term"]) in norm(lines[term["line"]-1]), term
    out={}
    a.output.mkdir(parents=True,exist_ok=True)
    with tempfile.TemporaryDirectory(prefix="glyph-term-eval-") as tmp:
        folders=[(Path(tmp)/f"solo-{i}",[f]) for i,f in enumerate(files)]
        folders.append((Path(tmp)/"collection",files))
        for path,cases in folders:
            prepare(binary,a.research,path,[f["path"] for f in cases])
            entries=full_candidates(binary,path)
            stats=summarize(entries,cases)
            report8=report(binary,path,limit=8)["article_ontology"]["candidates"]["items"]
            report15=report(binary,path,limit=15)["article_ontology"]["candidates"]["items"]
            assert [p["id"] for p in entries[:8]] == [p["id"] for p in report8]
            assert [p["id"] for p in entries[:15]] == [p["id"] for p in report15]
            out[path.name]={"paths":[f["path"] for f in cases],"retained":len(entries),
                            "stats":stats,"top8":entries[:8]}
            (a.output / (path.name+".txt")).write_text(
                command(binary,path,"ontology","--limit","8"))
            print(path.name,len(entries),{k:(v["exact"],v["inclusive"],v["total"]) for k,v in stats.items()})
        collection=folders[-1][0]
        out["qualified"]=[qualifier(binary,collection,q) for q in frozen["qualified_tables"]]
        relation_rows=report(binary,collection)["article_ontology"].get("relation_candidates", {}).get("items", [])
        n=frozen["negative_heading"]
        out["negative_reversal"]=[
            r for r in relation_rows if r["evidence"]["path"]==n["path"]
            and r["kind"]=="is-a" and norm(r["subject"]["text"])==n["term"]
            and norm(r["object"]["text"])==n["contrasted"]]
        for label,name in [("agent knowledge","qualified"),("coordination burden","measure"),("centralized training","negative")]:
            result=command(binary,collection,"ontology","--limit","8","show",label,optional=True)
            (a.output/(name+".txt")).write_text(result or "No resolved candidate.\n")
    (a.output/"results.json").write_text(json.dumps(out,ensure_ascii=False,indent=2)+"\n")


if __name__=="__main__":
    main()
