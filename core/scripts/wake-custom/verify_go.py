#!/usr/bin/env python3
"""Compare the offline ARM64/native Go wake-test with LiteRT on supplied WAVs."""
import argparse
import collections
import importlib.util
import json
from pathlib import Path
import subprocess
import sys

HERE = Path(__file__).resolve().parent
spec = importlib.util.spec_from_file_location("wake_tflite", HERE.parent / "wake-tflite.py")
wt = importlib.util.module_from_spec(spec)
spec.loader.exec_module(wt)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--client", required=True, help="path to station-client binary")
    parser.add_argument("--qemu", help="optional path to qemu-aarch64")
    parser.add_argument("--model", default=str(HERE / "model.tflite"))
    parser.add_argument("--manifest", required=True, help="JSONL records: path, kind, voice")
    parser.add_argument("--voice", help="optional exact voice name")
    args = parser.parse_args()
    with open(args.manifest, encoding="utf-8") as f:
        rows = [json.loads(line) for line in f if line.strip()]
    if args.voice:
        rows = [row for row in rows if row["voice"] == args.voice]
    if not rows:
        parser.error("no matching examples")

    wt.SMOOTH = 5
    sp = wt.Spotter(args.model)
    names = {1: "gemini", 2: "gpt", 3: "stop", 4: "snooze", 5: "resume"}
    cutoffs = [.5, .5, .55, .5, .4, .7]
    cmd = ([args.qemu] if args.qemu else []) + [args.client, "wake-test", "-model", args.model, "--"]
    counts = collections.defaultdict(collections.Counter)
    worst = mismatches = 0
    for start in range(0, len(rows), 128):
        batch = rows[start:start + 128]
        result = subprocess.check_output(cmd + [r["path"] for r in batch], text=True)
        for row, line in zip(batch, result.splitlines(), strict=True):
            actual = json.loads(line)
            pcm = wt.read_wav(Path(row["path"]).read_bytes())
            predicted = wt.decide(sp.score(pcm), names, cutoffs)
            worst = max(worst, abs(actual["score"] - predicted["score"]))
            if (actual["kind"], actual["class"]) != (predicted["kind"], predicted["class"]):
                mismatches += 1
            counts[row["kind"]][actual["kind"] or "-"] += 1
    print(json.dumps(dict(sorted(counts.items())), sort_keys=True))
    print(f"examples={len(rows)} decision_or_class_mismatch={mismatches} max_score_error={worst:.7f}")
    if mismatches or worst > 0.001:
        sys.exit("Go/LiteRT parity check failed")


if __name__ == "__main__":
    main()
