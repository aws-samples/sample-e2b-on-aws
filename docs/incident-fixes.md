# Sandbox stability fixes

Branch `fix/incident-backports`, based on `main`. It fixes three failures that were reproduced on a
live stack with `main` (client nodes `r8i.24xlarge`), then tested again with the fixes.

| Failure | On `main` | On this branch |
|---|---|---|
| A page fault that panics or is never answered hangs the VM. The next pause never returns and keeps one of the API's 256 eviction slots | VM and slot still held after 7 minutes | panic: sandbox ends at once. No answer: pause gives up after 120 s, the VM is killed and the slot freed |
| A VM crashes and the API does not notice | connect 404, resume 409, GET 200 until the sandbox times out | connect and resume start it from its last snapshot; without a snapshot every call answers 404 |
| Too many guest vCPUs on a nested-virtualization node | 150 sandboxes of 8 vCPUs accepted, 28 dead (`KVM_EXIT_FAIL_ENTRY`) | 84 accepted, all alive under CPU load, the rest refused with 503/504 |

Resuming from the last snapshot loses what the sandbox did after that snapshot.

## What changed

- **Page faults and pause**: `uffd/userfaultfd`, `block/cache.go`, `block/streaming_chunk.go`,
  `api/internal/orchestrator/delete_instance.go`. From upstream `54caf9d62`, `ace695a10` and
  `2e9f80bc9`, only the parts needed here.
- **Crashed sandboxes**: nodes list them as ended for two minutes and the API ends their record at
  its next sync (20 s). From upstream `207cf90cb`, switched on by `SANDBOX_ENDED_ON_NODE` in
  `nomad/origin/orchestrator.hcl`. `keep_alive.go` is ours: connect ends the record itself when the
  node answers that it does not have the sandbox.
- **vCPU limit**: ours. `MAX_GUEST_VCPUS_PER_NODE` is 7x the client type's vCPUs on nested
  virtualization and 0 (no limit) on bare metal, computed in `infra-iac/terraform/main.tf`.
- **VPC Block Public Access**: the new-VPC template has `ExcludePublicSubnetsFromBPA`, default
  `false`. Set it to `true` in an account that runs Block Public Access in block-ingress mode.

The changes under `packages/` are lost at the next upstream sync unless they are applied again.

## Deploy

New stack: set `RepoBranch` to `fix/incident-backports` and follow the README.

Existing stack: restarting the orchestrator ends the sandboxes on that node, so pause them or pick a
quiet time.

1. Check out the branch on the bastion.
2. Add the limit to `/opt/config.properties` if `max_guest_vcpus_per_node` is not there, for example
   `max_guest_vcpus_per_node=672` for `r8i.24xlarge`. Do not rerun the terraform step just for this:
   it issues a new admin token.
3. `sudo bash deploy-all.sh --only build`, then `--only prepare`.
4. Restart the API first. Its job file does not change, so Nomad would keep the old image running:
   `source nomad/nomad.sh && nomad job restart -batch-size=1 -batch-wait=40s api`
5. `sudo bash deploy-all.sh --only deploy`.
6. Check that the running API image digest is the one tagged `latest` in ECR.

Plan capacity before this reaches production: a node now takes 84 sandboxes of 8 vCPUs or 168 of 4,
and refuses the rest.

## Try it

- **Crash**: create a sandbox, pause and resume it, then `kill -9` its `firecracker` process on the
  client node. connect must return 201 and the files from the snapshot must be there.
- **vCPU limit**: create 8-vCPU sandboxes until creation fails. On one `r8i.24xlarge` that is at 84,
  and every one must still run a command.
- **Regression**: `python3 tools/api-smoke-test.py` and `python3 tools/api-load-test.py`.

The page-fault cases need a build with fault injection, which is not in this branch. The unit test is
`TestFaultPage_PanicSignalsFailure`.

## Known limits

- The cause of the original page-fault panics is not known. The fix limits the damage to one sandbox.
- 7x is a margin, not a measured edge: 7.5x ran and 8.3x crashed on one node of one type.
- When every node is full, a create waits up to about 70 s before it fails.
