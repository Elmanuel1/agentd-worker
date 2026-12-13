# EKS

On Kubernetes, sandboxes run under Anthropic's `cma-sandboxes` chart and its dispatcher, unchanged,
pointed at agentd. agentd-worker adds the sandbox image, the egress rules, the nodes and the reaper.

1. **Cluster.** EKS on EC2 with Cilium as the CNI and Karpenter. Apply `deploy/eks/nodeclass.yaml`,
   Graviton nodes with gVisor's `runsc`, and one of the two node pools, each labelled and tainted as
   the chart's `gvisor` RuntimeClass expects. EKS on Fargate cannot run Cilium or mount the chart's
   EBS volumes.
   - `nodepool-on-demand.yaml`: on-demand nodes, removed only once empty. Karpenter never stops a
     running sandbox, and the pool still scales to zero.
   - `nodepool-spot.yaml`: spot nodes first, consolidated when under-used. It costs less, but a spot
     reclaim (two minutes' notice), a consolidation or a drift kills the sandboxes on that node, and
     the reaper answers their open tool calls with an error. Its budget limits consolidation and
     drift to one node in ten at a time; a spot reclaim ignores it.

   Both pools are named `agentd-sandboxes`, so applying the other one switches the cluster over.

   Then install the Agent Sandbox controller the chart creates its sandboxes through, with its
   extensions, from release v1.0.1, the one Anthropic's recipe runs on: `kubectl apply -f` that
   release's `sandbox.yaml` and `extensions.yaml`, with the controller's image pinned by digest.
2. **Images.** Build `image/sandbox/Dockerfile` from the repository root. For our cloud, give it
   the root CA that signs the proxies' interception certificates and the egress proxy controller's
   certificate (`--build-arg AGENTD_CLOUD=1 --build-context proxy-ca=<dir>`, where `<dir>` holds
   that root as `ca.crt`: one file serves both, and the build reads no other name); build it
   without them for a self-hosted environment. The controller's session token URL
   (`https://<controller>:8443/v1/session-tokens`) is not built in: the relay reads it as
   `AGENTD_SESSION_TOKEN_URL` from the work secret's environment variables, beside the pair proxy's
   `HTTPS_PROXY`. Without it the relay forwards with no session token, which a proxy without
   tenancy accepts.
   Each version tag also publishes it, built with `AGENTD_CLOUD=1` and no proxy CA, as
   `ghcr.io/elmanuel1/agentd-sandbox:<tag>`, signed keylessly by `.github/workflows/release.yml`
   on that tag: for our cloud without an egress proxy, copy it by digest instead of building.
   Push it to your registry as `agentd-sandbox`, and mirror Anthropic's `cma-dispatcher` beside it
   by digest: the chart pulls both from one registry. Mirror the dispatcher of the cma-sandbox
   version the Dockerfile's base pins.
3. **Secret.** In namespace `cma`, create `cma-environment` with `ANTHROPIC_BASE_URL` (agentd),
   `ANTHROPIC_ENVIRONMENT_ID` and `ANTHROPIC_ENVIRONMENT_KEY`. For our cloud the id is `runtime`
   and the key is agentd's runtime key; for a self-hosted environment, its id and environment key.
   Then the dispatcher's TLS Secret and CA ConfigMap, as the chart's README describes.
4. **Egress.** Apply `deploy/eks/networkpolicy-proxy.yaml`, so sandboxes reach the pair proxies on
   8080 and the controller's token port 8443, and `deploy/eks/cilium-egress.yaml` with agentd's
   CIDR, so they reach nothing else in public. Both go in before the chart, so no sandbox runs
   before they hold.
5. **Chart.** Install it with `deploy/eks/values.yaml`, setting `image.registry`, both digests and
   `egress.cmaServer.cidr` to agentd's address.
6. **Reaper.** Apply `deploy/eks/reaper.yaml` with agentd-worker's image. It reads the same Secret,
   and answers the tool calls of a pod that died without its own shutdown.

The dispatcher, the reaper and, for the runtime key, the proxy are the only holders of a key. No
sandbox holds one.

**Known gap: DNS.** Sandboxes reach the cluster's DNS, which resolves any name, and a lookup can
carry data in the name it asks for. Cilium's deny rules match addresses, not names, so they leave
DNS open. Closing it takes a Cilium DNS policy that answers only for agentd's and the proxy's names.

**Known gap: the hop to the pair proxy is cleartext.** Stock iron-proxy's tunnel listener has no
TLS, so the relay sends the `CONNECT` and its `Proxy-Authorization: Bearer` session token to the
pair proxy over plain TCP on the pod network. The tunnelled traffic itself is TLS end to end. The
token lives an hour, names one session and works only on its own pair's proxy (`aud`), so a
reader of the pod network can act as that session there until it expires. Closing it takes
encryption at the network layer, such as Cilium transparent encryption (WireGuard) between nodes.
