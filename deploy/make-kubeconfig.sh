#!/usr/bin/env bash
# Creates the Simple K8S service account in a cluster and writes a self-contained
# kubeconfig (embedded CA + token, no file paths) that the API container can use.
#
#   ./deploy/make-kubeconfig.sh                       # current kubectl context
#   ./deploy/make-kubeconfig.sh --context prod --out ./deploy/k8s-editor.kubeconfig
#
# Options:
#   --context NAME         kubectl context to read from / install into (default: current)
#   --server URL           API server address AS SEEN FROM THE CONTAINER (default: the context's)
#   --tls-server-name N    expected name in the server certificate when --server uses another host
#   --out FILE             where to write the kubeconfig (default: deploy/k8s-editor.kubeconfig)
#   --cluster-admin        also bind cluster-admin to the service account (see README: trade-offs)
#
# Needs kubectl and permission to create ClusterRoles/ClusterRoleBindings.
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ns=k8s-editor
sa=k8s-editor
out="$here/k8s-editor.kubeconfig"
ctx="" server="" tls_name="" cluster_admin=0

while [ $# -gt 0 ]; do
  case "$1" in
    --context) ctx="$2"; shift 2 ;;
    --server) server="$2"; shift 2 ;;
    --tls-server-name) tls_name="$2"; shift 2 ;;
    --out) out="$2"; shift 2 ;;
    --cluster-admin) cluster_admin=1; shift ;;
    -h|--help) sed -n '2,17p' "$0"; exit 0 ;;
    *) echo "unknown option: $1" >&2; exit 2 ;;
  esac
done

command -v kubectl >/dev/null || { echo "kubectl is required" >&2; exit 1; }
k=(kubectl)
[ -n "$ctx" ] && k+=(--context "$ctx")

echo "==> Applying namespace, service account and RBAC (deploy/rbac.yaml)"
"${k[@]}" apply -f "$here/rbac.yaml" >/dev/null

if [ "$cluster_admin" = 1 ]; then
  echo "==> Binding cluster-admin to $ns/$sa (--cluster-admin)"
  "${k[@]}" create clusterrolebinding k8s-editor-cluster-admin --clusterrole=cluster-admin \
    --serviceaccount="$ns:$sa" --dry-run=client -o yaml | "${k[@]}" apply -f - >/dev/null
fi

echo "==> Creating a long-lived token for the service account"
"${k[@]}" apply -f - >/dev/null <<YAML
apiVersion: v1
kind: Secret
metadata:
  name: $sa-token
  namespace: $ns
  annotations:
    kubernetes.io/service-account.name: $sa
type: kubernetes.io/service-account-token
YAML

token=""
for _ in $(seq 1 30); do
  token="$("${k[@]}" -n "$ns" get secret "$sa-token" -o jsonpath='{.data.token}' 2>/dev/null | base64 -d 2>/dev/null || true)"
  [ -n "$token" ] && break
  sleep 1
done
[ -n "$token" ] || { echo "the token was not issued; check the secret $ns/$sa-token" >&2; exit 1; }
ca="$("${k[@]}" -n "$ns" get secret "$sa-token" -o jsonpath='{.data.ca\.crt}')"
[ -n "$server" ] || server="$("${k[@]}" config view --minify -o jsonpath='{.clusters[0].cluster.server}')"

umask 077
{
  echo "apiVersion: v1"
  echo "kind: Config"
  echo "clusters:"
  echo "- name: k8s-editor"
  echo "  cluster:"
  echo "    server: $server"
  echo "    certificate-authority-data: $ca"
  [ -n "$tls_name" ] && echo "    tls-server-name: $tls_name"
  echo "users:"
  echo "- name: k8s-editor"
  echo "  user:"
  echo "    token: $token"
  echo "contexts:"
  echo "- name: k8s-editor"
  echo "  context: {cluster: k8s-editor, user: k8s-editor}"
  echo "current-context: k8s-editor"
} > "$out"

echo "==> Wrote $out. It contains a credential: keep it out of git."

# The API container runs as an unprivileged user that must be able to read the file.
# Grant that one user access instead of opening the file to everybody.
api_uid=65532
if [ "$(uname -s)" = Linux ] && ! setfacl -m "u:$api_uid:r" "$out" 2>/dev/null; then
  echo "!!  The API container cannot read it yet (setfacl is missing or not supported here). Run:" >&2
  echo "      sudo chown $api_uid '$out'" >&2
fi
echo "    Point KUBECONFIG_FILE in .env at it."
