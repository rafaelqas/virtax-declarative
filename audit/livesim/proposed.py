"""Checks proposed for scripts/verify.py, as (anchor line, code to insert before it).

run.py --proposed inserts them in memory. verify.py on disk is never changed.
"""
CHECKS = [
    ("def main():", '''
KINDS = {"network": "networks", "disk": "disks", "machine": "machines", "point": "points"}
CLEANUP_TRIES = 30  # ten seconds apart

def inventory():
    """Every object the key can see, frozen Point disks included. Needs a dedicated cluster."""
    return {kind: {o["id"]: (o.get("name"), o.get("size"), o.get("labels"))
                   for o in json.loads(run("vx", "--json", kind, "list").stdout)[key]}
            for kind, key in KINDS.items()}

def unchanged(step, before, tries=1):
    for left in reversed(range(tries)):
        now = inventory()
        if now == before:
            return record(step + ": server unchanged")
        if left:
            time.sleep(10)
    record(step + ": server differs", before={k: sorted(v) for k, v in before.items()},
           now={k: sorted(v) for k, v in now.items()})
    require(False, step + ": server inventory differs")

'''),
    ('    tofu("apply", "-auto-approve", "-target=virtax_machine.source")', '''
    baseline = inventory()
    require(baseline["disk"], "Create an external sentinel first")
'''),
    ("    plan(0)\n    network =", '''
    for machine, value in ((source, "from-source"), (fork, "from-fork")):
        require(redis(machine, "SET", "divergence", value).stdout.strip() == "OK", "Cannot write after fork")
    for machine, value in ((source, "from-source"), (fork, "from-fork")):
        require(redis(machine, "GET", "divergence").stdout.strip() == value, "Fork is not isolated")
    require(run_id(source) == before, "Source process was disturbed")
    record("source and fork diverge")
    seen = inventory()
    plan(0)
    unchanged("plan", seen)
'''),
    ('    record("live validation complete")', '''
    unchanged("cleanup", baseline, CLEANUP_TRIES)
'''),
]
