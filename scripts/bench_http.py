#!/usr/bin/env python3
"""Measure HTTP cold start and warm request latency for the tinyrag server."""

import argparse
import json
import socket
import subprocess
import sys
import time
import urllib.request


def free_port():
    sock = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
    sock.bind(("127.0.0.1", 0))
    port = sock.getsockname()[1]
    sock.close()
    return port


def wait_health(port, timeout=5.0):
    deadline = time.perf_counter() + timeout
    while time.perf_counter() < deadline:
        try:
            with urllib.request.urlopen("http://127.0.0.1:%d/api/health" % port, timeout=1) as response:
                response.read()
                return True
        except Exception:
            time.sleep(0.0002)
    return False


def percentile(sorted_values, fraction):
    if not sorted_values:
        return 0.0
    index = int(round((len(sorted_values) - 1) * fraction))
    return sorted_values[max(0, min(len(sorted_values) - 1, index))]


def load_questions(path):
    items = []
    with open(path, "r", encoding="utf-8") as handle:
        for line in handle:
            line = line.strip()
            if not line or line.startswith("#"):
                continue
            items.append(json.loads(line))
    return items


def cold_start(binary, index, runs):
    latencies = []
    for _ in range(runs):
        port = free_port()
        started = time.perf_counter()
        process = subprocess.Popen(
            [binary, "-serve", "127.0.0.1:%d" % port, "-index", index],
            stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
        )
        try:
            if not wait_health(port):
                raise RuntimeError("server did not answer /api/health")
            latencies.append((time.perf_counter() - started) * 1000.0)
        finally:
            process.terminate()
            try:
                process.wait(timeout=2)
            except subprocess.TimeoutExpired:
                process.kill()
    sorted_values = sorted(latencies)
    return {
        "runs": len(sorted_values),
        "min_ms": round(sorted_values[0], 2),
        "median_ms": round(percentile(sorted_values, 0.5), 2),
        "max_ms": round(sorted_values[-1], 2),
        "all_ms": [round(value, 2) for value in sorted_values],
    }


def warm_requests(binary, index, questions, total):
    port = free_port()
    process = subprocess.Popen(
        [binary, "-serve", "127.0.0.1:%d" % port, "-index", index],
        stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
    )
    try:
        if not wait_health(port):
            raise RuntimeError("server did not start")
        url = "http://127.0.0.1:%d/api/ask" % port
        bodies = [json.dumps({"question": item["question"]}).encode("utf-8") for item in questions]
        for body in bodies:
            request = urllib.request.Request(url, data=body, headers={"Content-Type": "application/json"})
            with urllib.request.urlopen(request, timeout=5) as response:
                response.read()
        latencies = []
        for index in range(total):
            body = bodies[index % len(bodies)]
            request = urllib.request.Request(url, data=body, headers={"Content-Type": "application/json"})
            started = time.perf_counter()
            with urllib.request.urlopen(request, timeout=5) as response:
                payload = json.loads(response.read().decode("utf-8"))
            latencies.append((time.perf_counter() - started) * 1000.0)
            if payload.get("abstained"):
                raise RuntimeError("unexpected abstain for %s" % payload.get("retrieval", {}).get("seeds"))
        sorted_values = sorted(latencies)
        return {
            "requests": len(sorted_values),
            "p50_ms": round(percentile(sorted_values, 0.50), 2),
            "p95_ms": round(percentile(sorted_values, 0.95), 2),
            "mean_ms": round(sum(sorted_values) / len(sorted_values), 2),
            "max_ms": round(sorted_values[-1], 2),
        }
    finally:
        process.terminate()
        try:
            process.wait(timeout=2)
        except subprocess.TimeoutExpired:
            process.kill()


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--binary", required=True)
    parser.add_argument("--index", required=True)
    parser.add_argument("--gold", default="eval/gold.jsonl")
    parser.add_argument("--cold-runs", type=int, default=20)
    parser.add_argument("--warm-requests", type=int, default=360)
    parser.add_argument("--out", default="")
    args = parser.parse_args()
    questions = load_questions(args.gold)
    report = {
        "cold_start": cold_start(args.binary, args.index, args.cold_runs),
        "warm_http": warm_requests(args.binary, args.index, questions, args.warm_requests),
    }
    print(json.dumps(report, indent=2, sort_keys=True))
    if args.out:
        with open(args.out, "w", encoding="utf-8") as handle:
            json.dump(report, handle, indent=2, sort_keys=True)
            handle.write("\n")
    return 0


if __name__ == "__main__":
    sys.exit(main())
