#!/usr/bin/env bash
# Records docs/demo.gif against a throwaway kind cluster, using its own kubeconfig (never yours).
#
# Needs: docker, kind, kubectl, vhs (brew install kind vhs)
# Clean up afterwards with: kind delete cluster --name k8ui-demo
set -euo pipefail

cd "$(dirname "$0")/.."

for tool in docker kind kubectl vhs go; do
  command -v "$tool" >/dev/null || { echo "missing: $tool" >&2; exit 1; }
done

cluster=k8ui-demo
export KUBECONFIG="$PWD/demo/kubeconfig"

if ! kind get clusters 2>/dev/null | grep -qx "$cluster"; then
  kind create cluster --name "$cluster" --kubeconfig "$KUBECONFIG" --wait 120s
fi

kubectl apply -f demo/manifests.yaml

for d in web api worker; do
  kubectl -n shop rollout status "deploy/$d" --timeout=180s
done
kubectl -n shop wait --for=condition=complete job/migrate --timeout=180s

# Let the payment-gateway pod reach CrashLoopBackOff and the worker build up some logs.
echo "waiting for payment-gateway to crash-loop..."
for _ in $(seq 60); do
  if kubectl -n shop get pod payment-gateway -o jsonpath='{.status.containerStatuses[0].state.waiting.reason}' 2>/dev/null | grep -q CrashLoopBackOff; then
    break
  fi
  sleep 2
done

go build -o k8ui .
mkdir -p docs
vhs demo/demo.tape

echo "wrote docs/demo.gif (delete the cluster with: kind delete cluster --name $cluster)"
