import concurrent.futures, json, pathlib, subprocess, time, socket, sys, statistics

p = pathlib.Path.cwd()
b = pathlib.Path(sys.argv[1])
control = b / "control"
native = b / "native/cloudpiercer"


def port():
    with socket.socket() as s:
        s.bind(("127.0.0.1", 0))
        return s.getsockname()[1]


def launch(binary, args, log):
    with open(log, "wb") as out:
        return subprocess.Popen([str(binary), *map(str, args)], stdout=out, stderr=out)


def stop(proc):
    if proc.poll() is None:
        proc.terminate()
        try:
            proc.wait(timeout=8)
        except subprocess.TimeoutExpired:
            proc.kill()
            proc.wait()


def rss(pid):
    rows = [
        list(map(int, x.split()))
        for x in subprocess.check_output(
            ["ps", "-axo", "pid=,ppid=,rss="], text=True
        ).splitlines()
    ]
    ids = {pid}
    while True:
        new = ids | {a for a, b, c in rows if b in ids}
        if new == ids:
            break
        ids = new
    return sum(c for a, b, c in rows if a in ids)


import http.client, threading


class Client:
    def __init__(self, port, index):
        self.conn = http.client.HTTPConnection("127.0.0.1", port, timeout=5)
        self.headers = {
            "Content-Type": "application/json",
            "Accept": "application/json, text/event-stream",
            "Authorization": "Bearer "
            + (p / ("token-a" if index % 2 == 0 else "token-b")).read_text().strip(),
        }
        self.seq = 0
        data = self.rpc(
            "initialize",
            {
                "protocolVersion": "2025-11-25",
                "capabilities": {},
                "clientInfo": {"name": "rel022-persistent", "version": "1"},
            },
        )
        self.headers["MCP-Protocol-Version"] = data["protocolVersion"]
        self.rpc("notifications/initialized", {}, False)
        self.rpc("tools/list", {})
        self.rpc(
            "tools/call",
            {"name": "list_device_tools", "arguments": {"device_id": "fixture"}},
        )

    def rpc(self, method, params, request=True):
        self.seq += 1
        msg = {"jsonrpc": "2.0", "method": method, "params": params}
        if request:
            msg["id"] = self.seq
        self.conn.request("POST", "/mcp", json.dumps(msg), self.headers)
        r = self.conn.getresponse()
        sid = r.getheader("Mcp-Session-Id")
        if sid:
            self.headers["Mcp-Session-Id"] = sid
        if r.status >= 300:
            raise RuntimeError(str(r.status) + " " + r.read().decode()[:200])
        raw = r.read().decode()
        if not request:
            return None
        if "text/event-stream" in (r.getheader("Content-Type") or ""):
            messages = [
                json.loads(s[5:].strip())
                for s in raw.splitlines()
                if s.startswith("data:")
            ]
            data = next(m for m in messages if m.get("id") == self.seq)
        else:
            data = json.loads(raw)
        if "error" in data:
            raise RuntimeError(str(data["error"]))
        return data["result"]

    def read(self):
        t = time.monotonic_ns()
        r = self.rpc(
            "tools/call",
            {
                "name": "call_device_tool",
                "arguments": {
                    "device_id": "fixture",
                    "name": "read_file",
                    "arguments": {"path": str(p / "work/fixture.txt")},
                },
            },
        )
        dt = (time.monotonic_ns() - t) / 1e6
        if r.get("isError") or "REL022 synthetic read marker" not in json.dumps(r):
            raise RuntimeError("unexpected read result")
        return dt

    def close(self):
        self.conn.close()


def sample(side, round):
    work, http = port(), port()
    server = launch(
        control,
        [
            "server",
            "-work",
            f"127.0.0.1:{work}",
            "-http",
            f"127.0.0.1:{http}",
            "-cert",
            p / "server.pem",
            "-key",
            p / "server.key",
            "-ca",
            p / "ca.pem",
            "-registry",
            p / "registry.json",
        ],
        f"persistent-{side}-{round}-server.log",
    )
    dev = None
    clients = []
    try:
        for _ in range(100):
            try:
                with socket.create_connection(("127.0.0.1", http), timeout=0.1):
                    break
            except OSError:
                time.sleep(0.02)
        else:
            raise RuntimeError("server not ready")
        cold = time.monotonic()
        dev = launch(
            control if side == "control" else native,
            [
                "device",
                "-connect",
                f"127.0.0.1:{work}",
                "-cert",
                p / "device.pem",
                "-key",
                p / "device.key",
                "-ca",
                p / "ca.pem",
                "-dc-config",
                p / (side + ".json"),
            ],
            f"persistent-{side}-{round}-device.log",
        )
        start = time.monotonic()
        while True:
            r = subprocess.run(
                [
                    str(control),
                    "smoke",
                    "-url",
                    f"http://127.0.0.1:{http}/mcp",
                    "-token-file",
                    str(p / "token-a"),
                    "-device-id",
                    "fixture",
                    "-fixture",
                    str(p / "work/fixture.txt"),
                ],
                capture_output=True,
                timeout=22,
            )
            if r.returncode == 0 and b"REL022 synthetic read marker" in r.stdout:
                break
            if dev.poll() is not None or time.monotonic() - start > 15:
                raise RuntimeError("not ready")
            time.sleep(0.025)
        cold = (time.monotonic() - cold) * 1000
        idle = rss(dev.pid)
        clients = [Client(http, i) for i in range(4)]
        for c in clients:
            c.read()
        serial = [clients[0].read() for _ in range(60)]
        begin = time.monotonic()
        deadline = begin + 30

        def batch(c):
            result = []
            while time.monotonic() < deadline:
                result.append(c.read())
            return result

        with concurrent.futures.ThreadPoolExecutor(max_workers=4) as pool:
            parallel = list(pool.map(batch, clients))
        elapsed = time.monotonic() - begin
        return dict(
            cold_ms=cold,
            idle_kib=idle,
            side=side,
            round=round,
            serial_ms=serial,
            parallel_ms=[x for batch in parallel for x in batch],
            parallel_seconds=elapsed,
            rss_after_kib=rss(dev.pid),
            per_session=[len(batch) for batch in parallel],
        )
    finally:
        for c in clients:
            c.close()
        if dev is not None:
            stop(dev)
        stop(server)


with open("persistent-samples.jsonl", "w") as f:
    for r in range(1, 4):
        for side in ["control", "native"] if r % 2 else ["native", "control"]:
            x = sample(side, r)
            f.write(json.dumps(x) + "\n")
            f.flush()
            print(
                side,
                r,
                "serial median",
                round(statistics.median(x["serial_ms"]), 3),
                "parallel",
                len(x["parallel_ms"]),
                "rps",
                round(len(x["parallel_ms"]) / x["parallel_seconds"], 2),
                "RSS KiB",
                x["rss_after_kib"],
                flush=True,
            )
