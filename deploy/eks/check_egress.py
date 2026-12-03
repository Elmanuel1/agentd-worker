"""Fails unless the sandbox egress policy allows exactly the pair proxies on TCP 8080 and the
egress proxy controller on TCP 8443 (W7)."""
import sys

import yaml

WANT = [
    ({"agentd.dev/proxy-namespace": "true"}, {"app.kubernetes.io/name": "iron-proxy"}, 8080),
    (
        {"kubernetes.io/metadata.name": "agentd-controller"},
        {"app.kubernetes.io/name": "agentd-egress-proxy-controller"},
        8443,
    ),
]

policy = yaml.safe_load(open(sys.argv[1]))
spec = policy["spec"]
got = []
for rule in spec["egress"]:
    for peer in rule["to"]:
        for port in rule["ports"]:
            if port.get("endPort", port["port"]) != port["port"]:
                sys.exit(f"sandbox egress allows the port range {port['port']}-{port['endPort']}")
            got.append(
                (
                    peer["namespaceSelector"]["matchLabels"],
                    peer["podSelector"]["matchLabels"],
                    port["port"] if port.get("protocol", "TCP") == "TCP" else None,
                )
            )
sandboxes = {"anthropic.com/role": "sandbox"}
if spec["podSelector"]["matchLabels"] != sandboxes or spec["policyTypes"] != ["Egress"]:
    sys.exit("the policy does not select sandbox pods for egress")
if got != WANT:
    sys.exit(f"sandbox egress is {got}, want {WANT}")
print("sandbox egress: ok")
