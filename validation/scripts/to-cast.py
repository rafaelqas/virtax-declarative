"""Turn the two logs of script(1) into an asciicast v2 file. Usage: to-cast.py OUT TIMING CAST [COLUMNS ROWS]"""
import json, sys
out, timing, cast, *size = sys.argv[1:]
data = open(out, "rb").read()
data = data[data.index(b"\n") + 1:]  # the "Script started" line
columns, rows = map(int, size or (120, 34))
at, now = 0, 0.0
with open(cast, "w", encoding="utf-8", newline="\n") as f:
    f.write(json.dumps({"version": 2, "width": columns, "height": rows, "title": "Virtax Declarative 0.1.1 on a real Virtax 0.1.21 cluster"}) + "\n")
    for line in open(timing):
        first, count = line.split()[-2:]
        now += float(first)
        f.write(json.dumps([round(now, 3), "o", data[at:at + int(count)].decode("utf-8", "replace")]) + "\n")
        at += int(count)
print(f"{now:.0f} s")
