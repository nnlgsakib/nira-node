"""Copy the system contracts' ABIs from forge output into chain/sysabi (embedded in nirad).
Run after `forge build` whenever a contract's external interface changes:
    python scripts/gen_abi.py
"""
import json, os

HERE = os.path.dirname(os.path.abspath(__file__))
OUT = os.path.join(HERE, "..", "sysabi")
for name in ["SystemStaking", "SystemCommittee", "SystemRandom", "SystemFinality", "SystemReserve"]:
    art = json.load(open(os.path.join(HERE, "..", "contracts", "out", name + ".sol", name + ".json"), encoding="utf-8"))
    with open(os.path.join(OUT, name + ".json"), "w", encoding="utf-8", newline="\n") as f:
        json.dump(art["abi"], f, indent=1)
    print("wrote", name)
