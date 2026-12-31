#!/usr/bin/env python3
"""Run the 18 gold questions through a running RIE and report latency and peak RSS.

RIE listens for invocations on 8080 (and the Runtime API on 9001). This script
also exposes a small forwarding proxy on 127.0.0.1:9000 so the standard
invocations URL works. Peak RSS is read from /proc/<pid>/status (VmHWM/VmRSS)
for the bootstrap process spawned by RIE while the questions run.
"""

import argparse
import json
import os
import socket
import sys
import threading
import time
import urllib.request


def start_proxy(listen_port, target_port):
    server = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
    server.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
    server.bind(("127.0.0.1", listen_port))
    server.listen(64)

    def handle(client):
        try:
            upstream = socket.create_connection(("127.0.0.1", target_port), timeout=5)
        except OSError:
            client.close()
            return

        def pipe(source, sink):
            try:
                while True:
                    data = source.recv(65536)
                    if not data:
                        break
                    sink.sendall(data)
            except OSError:
                pass
            finally:
                try:
                    sink.shutdown(socket.SHUT_WR)
                except OSError:
                    pass

        first = threading.Thread(target=pipe, args=(client, upstream), daemon=True)
        second = threading.Thread(target=pipe, args=(upstream, client), daemon=True)
        first.start()
        second.start()
        first.join()
        second.join()
        client.close()
        upstream.close()

    def accept_loop():
        while True:
            try:
                client, _ = server.accept()
            except OSError:
                return
            threading.Thread(target=handle, args=(client,), daemon=True).start()

    threading.Thread(target=accept_loop, daemon=True).start()
    return server


class RssSampler(threading.Thread):
    def __init__(self):
        super().__init__(daemon=True)
        self.stop_flag = False
        self.peak_kb = 0
        self.peak_pid = None
        self.samples = 0
        self.pids = set()
        self.self_pid = os.getpid()

    def run(self):
        while not self.stop_flag:
            for name in os.listdir("/proc"):
                if not name.isdigit():
                    continue
                pid = int(name)
                if pid == self.self_pid:
                    continue
                try:
                    with open("/proc/%d/cmdline" % pid, "rb") as handle:
                        cmd = handle.read().replace(b"\0", b" ").decode("utf-8", "replace")
                    if "bootstrap" not in cmd or "aws-lambda-rie" in cmd or "gen_bench" in cmd:
                        continue
                    with open("/proc/%d/status" % pid, "r", encoding="utf-8") as handle:
                        status = handle.read()
                    rss = 0
                    hwm = 0
                    for line in status.splitlines():
                        if line.startswith("VmRSS:"):
                            rss = int(line.split()[1])
                        elif line.startswith("VmHWM:"):
                            hwm = int(line.split()[1])
                    value = hwm or rss
                    self.samples += 1
                    self.pids.add(pid)
                    if value > self.peak_kb:
                        self.peak_kb = value
                        self.peak_pid = pid
                except (OSError, ValueError):
                    continue
            time.sleep(0.0005)


def load_questions(gold_path):
    items = []
    with open(gold_path, "r", encoding="utf-8") as handle:
        for line in handle:
            line = line.strip()
            if not line or line.startswith("#"):
                continue
            items.append(json.loads(line))
    return items


def percentile(sorted_values, fraction):
    if not sorted_values:
        return 0.0
    index = int(round((len(sorted_values) - 1) * fraction))
    index = max(0, min(len(sorted_values) - 1, index))
    return sorted_values[index]


def invoke(url, event, timeout=15):
    body = json.dumps(event).encode("utf-8")
    request = urllib.request.Request(url, data=body, headers={"Content-Type": "application/json"})
    started = time.perf_counter()
    with urllib.request.urlopen(request, timeout=timeout) as response:
        payload = response.read()
    elapsed = (time.perf_counter() - started) * 1000.0
    return json.loads(payload.decode("utf-8")), elapsed


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--gold", default="eval/gold.jsonl")
    parser.add_argument("--port", type=int, default=9000, help="public invocations port (proxy)")
    parser.add_argument("--rie-port", type=int, default=8080, help="RIE invocation port")
    parser.add_argument("--memory-mb", type=int, default=256, help="memory gate for the RSS check")
    parser.add_argument("--out", default="", help="write the JSON summary here")
    parser.add_argument("--second-pass", action="store_true", help="run the questions a second time for warm numbers")
    args = parser.parse_args()

    items = load_questions(args.gold)
    proxy = start_proxy(args.port, args.rie_port)
    sampler = RssSampler()
    sampler.start()
    url = "http://127.0.0.1:%d/2015-03-31/functions/function/invocations" % args.port
    first_latency = None
    results = []
    errors = 0
    for index, item in enumerate(items):
        try:
            payload, elapsed = invoke(url, {"question": item["question"]})
        except Exception as error:
            errors += 1
            print("ERROR %s: %s" % (item["id"], error))
            continue
        if index == 0:
            first_latency = elapsed
        citations = payload.get("citations") or []
        abstained = bool(payload.get("abstained"))
        ok = (not abstained) and len(citations) > 0
        if not ok:
            errors += 1
        results.append((item["id"], elapsed, abstained, citations, payload.get("answer", "")))
        print("%s %s %7.2f ms  cited=%s  %s" % (
            "ok  " if ok else "FAIL", item["id"], elapsed,
            ",".join(citations) or "none", payload.get("answer", "")[:80]))
    warm = []
    if args.second_pass:
        for item in items:
            try:
                payload, elapsed = invoke(url, {"question": item["question"]})
                warm.append(elapsed)
            except Exception as error:
                errors += 1
                print("ERROR warm %s: %s" % (item["id"], error))
    time.sleep(0.2)
    sampler.stop_flag = True
    sampler.join()
    proxy.close()
    latencies = sorted([row[1] for row in results])
    peak_mb = sampler.peak_kb / 1024.0
    summary = {
        "questions": len(items),
        "answered_ok": len([row for row in results if (not row[2]) and row[3]]),
        "errors": errors,
        "cold_ms": round(first_latency, 2) if first_latency is not None else None,
        "p50_ms": round(percentile(latencies, 0.50), 2),
        "p95_ms": round(percentile(latencies, 0.95), 2),
        "mean_ms": round(sum(latencies) / len(latencies), 2) if latencies else 0.0,
        "max_ms": round(latencies[-1], 2) if latencies else 0.0,
        "warm_p50_ms": round(percentile(sorted(warm), 0.50), 2) if warm else None,
        "warm_p95_ms": round(percentile(sorted(warm), 0.95), 2) if warm else None,
        "peak_rss_kb": sampler.peak_kb,
        "peak_rss_mb": round(peak_mb, 2),
        "rss_samples": sampler.samples,
        "sampled_pids": len(sampler.pids),
        "memory_gate_mb": args.memory_mb,
        "memory_gate_passed": sampler.peak_kb <= args.memory_mb * 1024,
    }
    print("")
    print("RIE run: %(answered_ok)d/%(questions)d answered with citations, errors=%(errors)d" % summary)
    print("latency: first invoke (cold) %(cold_ms)s ms | p50 %(p50_ms)s ms | p95 %(p95_ms)s ms | mean %(mean_ms)s ms | max %(max_ms)s ms" % summary)
    if warm:
        print("second pass (warm): p50 %(warm_p50_ms)s ms | p95 %(warm_p95_ms)s ms" % summary)
    print("peak RSS: %(peak_rss_mb)s MB (%(peak_rss_kb)d kB, %(rss_samples)d samples from /proc)" % summary)
    print("memory gate: %(memory_gate_mb)d MB -> %(gate)s" % dict(summary, gate="PASS" if summary["memory_gate_passed"] else "FAIL"))
    if args.out:
        with open(args.out, "w", encoding="utf-8") as handle:
            json.dump(summary, handle, indent=2, sort_keys=True)
            handle.write("\n")
    if errors or not summary["memory_gate_passed"]:
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
