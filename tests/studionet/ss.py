"""Run with python3 tests/studionet/ss.py <local panel image>.

All containers share an isolated loopback network. Preload the two
client images below and a StudioNet panel image before running this test.
"""
import json
import re
import secrets
import subprocess
import sys
import time
from contextlib import contextmanager
from urllib.parse import urlencode

CURL = "curlimages/curl@sha256:7e4453d5b75226300a567e6b7b865d8c0da503d1550bbf5cd57849d69c8d9d4c"
SS = "shadowsocks/shadowsocks-libev@sha256:124d1bff89bf9e6be19d3843fdcd40c5f26524a7931c8accc5560a88d0a42374"
ORIGIN = "http://127.0.0.1:2053"
RELAY = "panel/api/xray/relay"
STUDIO = "panel/api/xray/studio"
# An alias on lo gives us a reachable control that isn't matched by the
# built-in private-address deny rules. The namespace has no external route.
TARGET = "http://1.2.3.4:2053/test/csrf-token"

INIT = """
ip addr add 1.2.3.4/32 dev lo
mkdir -p /etc/x-ui
while [ ! -f /tmp/pw ]; do sleep .1; done
./x-ui setting -username demo -password "$(cat /tmp/pw)" -webBasePath /test/ >/tmp/init 2>&1
rm /tmp/pw
exec ./x-ui
"""

# Only a request through this mock HTTP CONNECT proxy can return the marker.
# Ignore any automatic diagnostic traffic unrelated to our test target.
MOCK = r"""#!/bin/sh
IFS= read -r first || exit 1
case "$first" in "CONNECT 1.2.3.4:2053 "*) ;; *) exit 1 ;; esac
while IFS= read -r line && [ "${#line}" -gt 1 ]; do :; done
printf 'HTTP/1.1 200 Connection Established\r\n\r\n'
IFS= read -r request || exit 1
case "$request" in "GET /test/csrf-token "*) ;; *) exit 1 ;; esac
while IFS= read -r line && [ "${#line}" -gt 1 ]; do :; done
printf 'HTTP/1.1 200 OK\r\nContent-Length: 8\r\nConnection: close\r\n\r\nupstream'
"""


def docker(*args, data=None, check=True):
    return subprocess.run(["docker", *args], input=data, text=True, capture_output=True,
                          check=check, timeout=30)


@contextmanager
def container(image, network, script, *opts):
    cid = docker("run", "--rm", "--pull=never", "-d", "--network", network, *opts,
                 "--entrypoint", "sh", image, "-ec", script).stdout.strip()
    try:
        yield cid
    finally:
        docker("rm", "-f", cid, check=False)


def put(cid, name, value):
    # No credentials on the Docker command line or in assertion diagnostics.
    docker("exec", "-i", cid, "sh", "-ec", 'umask 077; cat >"$1.tmp"; mv "$1.tmp" "$1"',
           "sh", "/tmp/" + name, data=value)


def test(panel, client):
    def curl(*args, config=""):
        return docker("exec", "-i", client, "curl", "-q", "-fsS", "--noproxy", "",
                      "--max-time", "12", "-K", "-", *args, data=config, check=False)

    def request(path, fields=None, token=None, protocols=None):
        cfg = ""
        if token:
            cfg += f'header = "Authorization: Bearer {token}"\n'
        if protocols:
            cfg += f'header = "X-StudioNet-Protocols: {protocols}"\n'
        if fields is not None:
            csrf = request("csrf-token")["obj"]
            cfg += f'header = "X-CSRF-Token: {csrf}"\nheader = "Origin: {ORIGIN}"\n'
            cfg += 'header = "X-Requested-With: XMLHttpRequest"\n'
            cfg += f'data = "{urlencode(fields)}"\n'
        cookies = [] if token else ["-c", "/tmp/jar", "-b", "/tmp/jar"]
        r = curl(*cookies, ORIGIN + "/test/" + path, config=cfg)
        assert r.returncode == 0, (path, r.returncode)
        obj = json.loads(r.stdout)
        if fields is None:
            return obj
        assert obj["success"], path
        return obj.get("obj")

    def listening(port):
        table = docker("exec", panel, "cat", "/proc/net/tcp", "/proc/net/tcp6").stdout
        return any(row[1].endswith(f":{port:04X}") and row[3] == "0A"
                   for row in map(str.split, table.splitlines()) if len(row) >= 4)

    def wait_port(port, enabled=True):
        for _ in range(60):
            if listening(port) == enabled:
                return
            time.sleep(.1)
        raise AssertionError(("listener", port, enabled))

    pw = secrets.token_hex(16)
    put(panel, "pw", pw)
    wait_port(2053)
    request("login", {"username": "demo", "password": pw})
    upstream_pw = secrets.token_hex(16)
    ss = request(RELAY, dict(inbound="shadowsocks", protocol="http", country="MY", label="SS-test",
                             host="127.0.0.1", port=11001, username="demo", password=upstream_pw))
    assert ss["running"] and ss["method"] == "aes-128-gcm" and ss["password"]
    assert ss["password"] != upstream_pw and not any(ss.get(k) for k in ("uuid", "sni", "publicKey", "shortId"))
    rows = request(RELAY)["obj"]
    assert len(rows) == 1 and rows[0]["inbound"] == "shadowsocks"
    row = rows[0]
    assert row["port"] == ss["port"] and row["enabled"]
    detail = request(RELAY + "/" + str(row["id"]))["obj"]
    assert all(detail[k] == ss[k] for k in ("port", "method", "password"))
    cfg = json.loads(docker("exec", panel, "cat", "/app/bin/config.json").stdout)
    assert [x["protocol"] for x in cfg["inbounds"] if x["protocol"] in ("vless", "shadowsocks")] == ["shadowsocks"]
    name = "香港中转01-李明"
    grant = request(STUDIO, dict(Action="create", Name=name, Entry="edge.example.org", Scope="all_nodes"))
    assert grant["Token"] and len(grant["Grants"]) == 1
    sub = grant["Grants"][0]
    assert sub["ID"] and sub["Scope"] == "all_nodes" and sub["Enabled"] and sub["Name"] == name
    sub_port = sub["Ports"][row["node_id"]]
    assert sub_port != ss["port"]
    sub_password = None
    direct = None

    def check_feed(vless_names):
        nonlocal sub_password
        admin = request(STUDIO, dict(Action="server"))
        assert not admin.get("Token") and grant["Token"] not in json.dumps(admin)
        assert len(admin["Grants"]) == 1 and admin["Grants"][0]["ID"] == sub["ID"]
        assert admin["Grants"][0]["Name"] == name
        ports = admin["Grants"][0]["Ports"]
        assert ports[row["node_id"]] == sub_port
        legacy = request("studionet/v1/nodes", token=grant["Token"])
        modern = request("studionet/v1/nodes", token=grant["Token"], protocols="vless,ss")
        assert legacy["complete"] and modern["complete"]
        assert [n["name"] for n in legacy["nodes"]] == vless_names
        expected = sorted([*vless_names, "SS-test"])
        assert sorted(n["name"] for n in modern["nodes"]) == expected
        assert sorted(n["name"] for n in admin["Nodes"]) == expected
        assert all("connection" not in n for n in admin["Nodes"])
        for feed in (legacy, modern):
            assert feed["server_id"] == sub["ID"]
            assert feed["server_name"] == feed["subscription_name"] == name
            for n in feed["nodes"]:
                if n["name"] in vless_names:
                    conn = n["connection"]
                    assert conn["protocol"] == "vless" and conn["server"] == "edge.example.org"
                    assert conn["port"] == ports[n["node_id"]] and conn["port"] != direct["port"]
                    assert conn["uuid"] and conn["uuid"] != direct["uuid"]
                    assert conn["short_id"] and conn["short_id"] != direct["shortId"]

        def ss_row(nodes):
            return next(n for n in nodes if n["node_id"] == row["node_id"])

        node = ss_row(modern["nodes"])
        assert node["protocol"] == ss_row(admin["Nodes"])["protocol"] == "ss"
        assert node["health"] == ss_row(admin["Nodes"])["health"]
        if node["health"] == "ready":
            if sub_password is None:
                sub_password = node["connection"]["password"]
                assert re.fullmatch(r"[A-Z2-7]{26}", sub_password)
                assert sub_password not in (ss["password"], upstream_pw)
            assert node["connection"] == dict(server="edge.example.org", port=sub_port, protocol="ss",
                                              transport="tcp", cipher="aes-128-gcm", password=sub_password, udp=False)
            assert json.dumps(modern).count(sub_password) == 1
        else:
            assert "connection" not in node and sub_password not in json.dumps(modern)
        assert upstream_pw not in json.dumps(modern) and ss["password"] not in json.dumps(modern)
        public_data = json.dumps([grant, rows, request(RELAY)["obj"], admin, legacy])
        for secret in (ss["password"], sub_password, upstream_pw):
            assert secret not in public_data
        return node

    assert check_feed([])["health"] == "ready"
    name = "香港中转01-张三"
    request(STUDIO, dict(Action="rename", ID=sub["ID"], Name=name))
    assert request(STUDIO, dict(Action="link", ID=sub["ID"]))["Token"] == grant["Token"]
    assert check_feed([])["health"] == "ready"
    direct = request(RELAY, dict(inbound="vless", protocol="direct"))
    vless = ["服务器直连"]
    assert check_feed(vless)["health"] == "ready"
    print("PASS standalone SS, legacy VLESS-only feed and negotiated VLESS + SS feed", flush=True)

    put(panel, "mock", MOCK)
    docker("exec", panel, "chmod", "700", "/tmp/mock")
    docker("exec", "-d", panel, "sh", "-ec", "echo $$ >/tmp/proxy.pid; exec nc -lk -p 11001 -e /tmp/mock")
    wait_port(11001)
    start = "while [ ! -f /tmp/config ]; do sleep .1; done; exec ss-local -c /tmp/config"
    # Exercise the standalone share and the subscription with independent clients.
    with container(SS, "container:" + panel, start, "--platform", "linux/amd64") as local, \
            container(SS, "container:" + panel, start, "--platform", "linux/amd64") as guest:
        for cid, port, password, proxy in ((local, ss["port"], ss["password"], 10080),
                                           (guest, sub_port, sub_password, 10081)):
            put(cid, "config", json.dumps(dict(server="127.0.0.1", server_port=port,
                                               local_address="127.0.0.1", local_port=proxy,
                                               method=ss["method"], password=password)))
            wait_port(proxy)

        def probe(expect_upstream):
            for proxy in (10080, 10081):
                r = curl("--socks5-hostname", f"127.0.0.1:{proxy}", TARGET)
                if expect_upstream:
                    assert r.returncode == 0 and r.stdout == "upstream", ("SS to mock upstream", proxy)
                else:
                    assert r.returncode != 0 and not r.stdout, ("unexpected SS connectivity", proxy)

        probe(True)
        for enabled in (False, True):
            request("panel/api/inbounds/setEnable/" + str(row["id"]), dict(enable=str(enabled).lower()))
            # The primary gate may keep its listening socket while dropping traffic.
            # Subscription listeners must close, and neither client may pass data.
            wait_port(sub_port, enabled)
            assert check_feed(vless)["health"] == ("ready" if enabled else "disabled")
            probe(enabled)
        print("PASS ss-local 3.3.4, HTTP CONNECT, disable and re-enable", flush=True)
        docker("exec", panel, "sh", "-ec", 'kill "$(cat /tmp/proxy.pid)"')
        wait_port(11001, False)
        assert json.loads(curl(TARGET).stdout)["obj"], "direct control must remain reachable"
        assert all(listening(p) for p in (10080, 10081, ss["port"], sub_port))
        probe(False)
        print("PASS no direct fallback with a failed upstream", flush=True)
    logs = docker("logs", panel)
    assert all(secret not in logs.stdout + logs.stderr for secret in (ss["password"], sub_password, upstream_pw, grant["Token"]))
    print("PASS no credentials in lists, previews or panel logs", flush=True)


if __name__ == "__main__":
    with container(sys.argv[1], "none", INIT, "--cap-add=NET_ADMIN") as panel:
        with container(CURL, "container:" + panel, "exec sleep 900") as client:
            test(panel, client)
