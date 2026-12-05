#!/usr/bin/env python3
"""
Baton NAS Wake-on-LAN Bot (zero third-party dependencies, pure Python 3 stdlib).
Place your devices in `devices.json` beside this script, e.g.:
{
  "书房PC": { "mac": "AA:BB:CC:DD:EE:FF", "ip": "192.168.1.100", "broadcast": "192.168.1.255" }
}
"""
import json
import os
import re
import socket
import subprocess
import sys

MAC_RE = re.compile(r"(?:[0-9A-Fa-f]{2}[:-]){5}[0-9A-Fa-f]{2}")


def load_devices():
    bot_dir = os.environ.get("BATON_BOT_DIR") or os.path.dirname(os.path.abspath(__file__))
    cfg_path = os.path.join(bot_dir, "devices.json")
    if not os.path.isfile(cfg_path):
        return {}
    try:
        with open(cfg_path, "r", encoding="utf-8") as f:
            data = json.load(f)
            return data if isinstance(data, dict) else {}
    except Exception:
        return {}


def send_wol(mac: str, broadcast: str = "255.255.255.255", port: int = 9):
    clean = mac.replace(":", "").replace("-", "").strip()
    if len(clean) != 12:
        raise ValueError(f"无效的 MAC 地址: {mac}")
    mac_bytes = bytes.fromhex(clean)
    packet = b"\xff" * 6 + mac_bytes * 16
    with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as sock:
        sock.setsockopt(socket.SOL_SOCKET, socket.SO_BROADCAST, 1)
        sock.sendto(packet, (broadcast, port))
        if broadcast != "255.255.255.255":
            sock.sendto(packet, ("255.255.255.255", port))


def check_host_online(ip: str) -> bool:
    if not ip:
        return False
    cmd = ["ping", "-n", "1", "-w", "1000", ip] if os.name == "nt" else ["ping", "-c", "1", "-W", "1", ip]
    try:
        res = subprocess.run(cmd, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, timeout=3)
        return res.returncode == 0
    except Exception:
        return False


def reply(text: str, kind: str = "text", metadata=None):
    out = {"kind": kind, "text": text}
    if metadata:
        out["metadata"] = metadata
    print(json.dumps(out, ensure_ascii=False))


def main():
    raw = sys.stdin.read().strip()
    payload = json.loads(raw) if raw else {}
    inst = (payload.get("instruction") or "").strip()
    devices = load_devices()

    if not inst or inst in ("帮助", "help", "/wol", "列表"):
        if not devices:
            reply(
                "尚未配置 `devices.json`。\n你可以直接发送 MAC 地址唤醒，例如：`唤醒 AA:BB:CC:DD:EE:FF`，"
                "或在插件目录创建 `devices.json` 预设别名。"
            )
            return
        lines = ["当前已配置的局域网设备："]
        for name, info in devices.items():
            ip = info.get("ip", "")
            status = "在线" if check_host_online(ip) else "离线/未配置IP"
            lines.append(f"- **{name}**：MAC `{info.get('mac', '')}` · IP `{ip or '-'}` · {status}")
        lines.append("\n发送 `唤醒 <设备名>` 即可开机，发送 `状态 <设备名>` 查询在线状态。")
        reply("\n".join(lines))
        return

    # Status query
    if inst.startswith(("状态", "status", "ping")):
        for name, info in devices.items():
            if name.lower() in inst.lower():
                ip = info.get("ip", "")
                online = check_host_online(ip)
                reply(f"设备 **{name}** (`{ip or '未填IP'}`) 当前状态：**{'在线' if online else '离线'}**")
                return
        reply("未匹配到 `devices.json` 中的设备名，请发 `列表` 查看可用设备。")
        return

    # Wake by alias
    for name, info in devices.items():
        if name.lower() in inst.lower():
            mac = info.get("mac", "")
            broadcast = info.get("broadcast", "255.255.255.255")
            send_wol(mac, broadcast)
            reply(
                f"已向 **{name}** (`{mac}`) 发送 Wake-on-LAN 唤醒包（广播 `{broadcast}`）。\n"
                "若该主机已开启开机自启 `baton-runner`，约 20~40 秒后会在 Baton 自动上线。",
                metadata={"action": "wol", "target": name, "mac": mac},
            )
            return

    # Wake by direct MAC address
    m = MAC_RE.search(inst)
    if m:
        mac = m.group(0)
        send_wol(mac)
        reply(
            f"已向 `{mac}` 发送 Wake-on-LAN 唤醒魔术包。",
            metadata={"action": "wol", "mac": mac},
        )
        return

    reply("未识别到目标设备或 MAC 地址。请发送 `唤醒 <设备名>`、`唤醒 AA:BB:CC:DD:EE:FF` 或 `列表`。")


if __name__ == "__main__":
    main()
