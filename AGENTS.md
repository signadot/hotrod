# AGENTS.md

HotROD is a ride-sharing demo app for Signadot. All services are one Go binary: `go run ./cmd/hotrod <service>`.

## Services

- `frontend` (HTTP 8080): React UI in `services/frontend/react_app` plus the API. `/dispatch` looks up both locations in `location`, then publishes to the Kafka topic `DispatchDriver`. `/notifications` reads ride updates from Redis.
- `driver` (8082, health check only): consumes `DispatchDriver`, asks `route` for ETAs, writes "Driver X arriving in Y" to Redis.
- `location` (HTTP 8081, MySQL and Redis) and `route` (gRPC 8083) are called by the two above.

## Cluster

Signadot cluster `demo`, namespace `hotrod-istio`. The org has several clusters: always use `demo`, do not ask.
The cluster is shared and probed. Change nothing on it except your own sandbox.

## Run frontend and driver on this machine

Needs a healthy local connection: `signadot local status` must show a connected devbox.

```bash
signadot sandbox apply -f .signadot/dev/frontend-driver.yaml --set devbox-id=$(signadot local status -o json | jq -r .devboxSession.devboxId)
```

This creates sandbox `fe-driver-local` (1 day TTL), which sends traffic carrying its routing key for `frontend` and `driver` to localhost 8080 and 8082.

Build the UI with `make`, never with yarn or npm directly. `make` runs `scripts/build.sh`, which rewrites asset paths after the Vite build; without it the binary serves 404s for its own JS and CSS.

```bash
make build-frontend-app
```

Run each service in its own shell or in the background. Each command is one subshell, so the two environments do not mix:

```bash
( eval "$(signadot sandbox get-env fe-driver-local -l frontend)" && export REDIS_ADDR=redis.hotrod-istio.svc:6379 KAFKA_BROKER_ADDR=kafka-headless.hotrod-istio.svc:9092 LOCATION_ADDR=location.hotrod-istio.svc:8081 OTEL_EXPORTER_OTLP_ENDPOINT=http://jaeger.hotrod-istio.svc:4318 && exec go run ./cmd/hotrod frontend )
```

```bash
( eval "$(signadot sandbox get-env fe-driver-local -l driver)" && export REDIS_ADDR=redis.hotrod-istio.svc:6379 KAFKA_BROKER_ADDR=kafka-headless.hotrod-istio.svc:9092 ROUTE_ADDR=route.hotrod-istio.svc:8083 OTEL_EXPORTER_OTLP_ENDPOINT=http://jaeger.hotrod-istio.svc:4318 && test -n "$SIGNADOT_SANDBOX_NAME" && test -n "$SIGNADOT_SANDBOX_ROUTING_KEY" && exec go run ./cmd/hotrod driver )
```

Never start the driver any other way. `get-env` sets `SIGNADOT_SANDBOX_ROUTING_KEY`, which makes its Kafka consumer group `driver-<routing key>` instead of the baseline group `driver`, and `SIGNADOT_SANDBOX_NAME`, which makes it handle only rides routed to this sandbox. Without both, a local driver joins the baseline consumer group on the shared cluster and takes or drops other people's rides. The `test -n` guards refuse to start it otherwise.
The cluster Deployments use in-namespace short names, so the addresses above are set explicitly.

Check that both are up (each prints `ok`), then send a ride through the cluster with the sandbox's routing key:

```bash
curl -s localhost:8080/healthz; curl -s localhost:8082/healthz
KEY=$(signadot sandbox get fe-driver-local -o json | jq -r .routingKey)
curl -s -X POST http://frontend.hotrod-istio.svc:8080/dispatch -H 'Content-Type: application/json' -H "baggage: sd-routing-key=$KEY" -d '{"sessionID":424242,"requestID":1,"pickupLocationID":1,"dropoffLocationID":731}'
curl -s "http://frontend.hotrod-istio.svc:8080/notifications?sessionID=424242&cursor=0" -H "baggage: sd-routing-key=$KEY" | jq -c '.notifications[] | {w: .context.baselineWorkload, sandbox: .context.sandboxName, body}'
```

The driver's notifications must say `"sandbox":"fe-driver-local"`. The frontend's own notification does not appear in `/notifications`, on baseline either; that is expected.
Stop both processes when you are done. Leave the sandbox to expire unless asked to delete it.

## Definition of done for any change to a service

1. **Sandbox.** The changed services run in a sandbox from `.signadot/dev/` (for frontend and driver, as above).
2. **Smart tests.** All checks pass on the sandbox. The exit code is 0 even when a check fails, so gate on the JSON. SmartDiff differences in driver IDs and ETAs are random noise, not failures. Keep `-d smart-tests`: without it the CLI fails inside a git worktree.
   ```bash
   signadot st run -d smart-tests --sandbox fe-driver-local --publish -o json > /tmp/st.json
   jq -r .runID /tmp/st.json
   jq -e '[.Executions[] | select(.status.phase != "succeeded" or ([.results.checks.sandbox[]? | select((.errors // []) | length > 0)] | length > 0))] | length == 0' /tmp/st.json
   ```
3. **Playwright job.** Passes against the sandbox. The job clones `branch` from GitHub, so the tests come from that branch: use `main` unless you changed the tests and pushed. Pass is `N passed`, status `Succeeded`. An `Error getting logs: stream error` line is a log-stream blip.
   ```bash
   signadot job submit -f .signadot/testing/demo-playwright-job.yaml --set branch=main --set namespace=hotrod-istio --set sandbox=fe-driver-local --attach
   ```
4. **Plan.** Write a plan that runs the same request on baseline and on the sandbox (`routingContext.ref.sandboxRef: params.sandbox`) and checks the new behaviour on the sandbox. Then read every output.
   ```bash
   signadot plan create -f <plan.yaml> -o json | jq -r .id
   signadot plan run <plan-id> --param sandbox=fe-driver-local -o json | jq -r .id
   signadot plan x get-output <execution-id> <output-name>
   ```
   A failed `check` step does not fail the execution (still `completed`, exit 0); its output then has an `error` field. `run-container` steps may only use `mcr.microsoft.com/playwright:v1.45.1-jammy` (it has node), so write step scripts in node.
5. **Evidence.** The PR body has an `## Evidence` section listing the sandbox name, the smart test run ID, the job name and the plan execution ID, each with its result.
