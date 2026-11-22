"""Example Baton custom bot.yaml plugin (Python).

Copy this folder into your Runner's bots directory:
  Windows: %LOCALAPPDATA%\\Baton\\runner\\bots\\image-gen\\
  macOS:   ~/.baton/runner/bots/image-gen/

Replace the placeholder PNG generator with your real image generation API call
(using payload["attempt_id"] as your idempotency key).
"""
import base64
import json
import sys

# Minimal 1x1 blue PNG placeholder (replace with real image bytes from your API)
SAMPLE_PNG_B64 = (
    "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="
)


def main():
    payload = json.loads(sys.stdin.read() or "{}")
    prompt = (payload.get("instruction") or "").strip()
    attempt_id = payload.get("attempt_id", "")

    response = {
        "kind": "image",
        "text": f"已按提示词生成示例图片：{prompt or '（未提供提示词）'}\n（提示：在 bot.py 中替换为真实生图 API，幂等键 {attempt_id}）",
        "images": [
            {
                "name": "generated.png",
                "mime": "image/png",
                "base64": SAMPLE_PNG_B64,
            }
        ],
    }
    sys.stdout.write(json.dumps(response, ensure_ascii=False))


if __name__ == "__main__":
    main()
