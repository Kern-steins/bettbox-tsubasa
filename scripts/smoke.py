"""Run the desktop core's real frontend IPC without starting TUN or connecting to a node."""
import base64
import json
from pathlib import Path
import socket
import struct
import subprocess
import tempfile
from urllib.parse import quote


def exact(conn, size):
    buf = bytearray()
    while len(buf) < size:
        chunk = conn.recv(size - len(buf))
        if not chunk:
            raise EOFError("Core closed frontend IPC")
        buf.extend(chunk)
    return bytes(buf)


def request(conn, method, data):
    payload = json.dumps({"id": "test", "method": method, "data": data}).encode()
    conn.sendall(struct.pack("<I", len(payload)) + payload)
    size, = struct.unpack("<I", exact(conn, 4))
    if not 1 <= size <= 1024 * 1024:
        raise ValueError("Unexpected core response size")
    header, result = exact(conn, size).split(b"\n", 1)
    status = json.loads(header)
    if status["id"] != "test" or status["method"] != method or status["code"] != 0:
        raise RuntimeError(f"Unexpected core response: {status}")
    return result.decode("utf-8")


def smoke(core, profile):
    name = "🌐 测试 (Tsubasa)"
    uri = f"tsubasa://test%3Auser@vpn.example:15300?ip=10.9.0.8%2F24#{quote(name)}"
    with tempfile.TemporaryDirectory() as tmp, socket.socket() as server:
        server.bind(("127.0.0.1", 0))
        server.listen(1)
        server.settimeout(15)
        proc = subprocess.Popen([core.resolve(), str(server.getsockname()[1])], cwd=tmp)
        try:
            with server.accept()[0] as conn:
                conn.settimeout(15)
                for source in (uri, base64.b64encode(uri.encode()).decode()):
                    response = json.loads(request(conn, "parseNodes", source))
                    if response.get("error") or response["invalid"] or len(response["proxies"]) != 1:
                        raise ValueError("Failed to import a Tsubasa share link")
                    proxy = response["proxies"][0]
                    if proxy["type"] != "tsubasa" or proxy["name"] != name or proxy["password"] != "test:user":
                        raise ValueError("Incorrectly parsed Tsubasa share link")
                config = profile.read_text(encoding="utf-8")
                for kind in ("tsubasa", "tsubasa-tun"):
                    message = request(conn, "validateConfig", config.replace("type: tsubasa", "type: " + kind))
                    if message:
                        raise ValueError(message)
                if not request(conn, "validateConfig", config.replace("port: 15300", "port: 99999")):
                    raise ValueError("Core accepted an invalid port")
            if proc.wait(timeout=8):
                raise RuntimeError("Core failed to exit cleanly")
        finally:
            if proc.poll() is None:
                proc.kill()
                proc.wait()
    print(f"{core.name}: frontend link, Base64, Unicode name, YAML, invalid port and shutdown passed")


if __name__ == "__main__":
    import sys
    smoke(Path(sys.argv[1]), Path("examples/profile.yaml"))
