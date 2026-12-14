#!/usr/bin/env bash
# Records docs/demo.gif and a short cut for posts (demo/out/) against a throwaway kind cluster, using its own kubeconfig (never yours).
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

# metrics-server for the pods' CPU and MEM columns; kind's kubelets have self-signed certificates.
kubectl apply -f https://github.com/kubernetes-sigs/metrics-server/releases/download/v0.7.2/components.yaml
if ! kubectl -n kube-system get deploy metrics-server -o jsonpath='{.spec.template.spec.containers[0].args}' | grep -q kubelet-insecure-tls; then
  kubectl -n kube-system patch deploy metrics-server --type=json \
    -p '[{"op":"add","path":"/spec/template/spec/containers/0/args/-","value":"--kubelet-insecure-tls"}]'
fi
kubectl -n kube-system rollout status deploy/metrics-server --timeout=180s

# The Backup CRD first, so its objects in the manifests can be created.
kubectl apply -f demo/crd.yaml
kubectl wait --for condition=established crd/backups.shop.example.com --timeout=60s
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

echo "waiting for pod metrics..."
for _ in $(seq 60); do
  if kubectl -n shop top pods 2>/dev/null | grep -q worker; then
    break
  fi
  sleep 3
done

go build -o k8ui .
mkdir -p docs demo/out
vhs demo/demo.tape
vhs demo/short.tape

echo "wrote docs/demo.gif and demo/out/k8ui-short.{mp4,gif} (delete the cluster with: kind delete cluster --name $cluster)"
