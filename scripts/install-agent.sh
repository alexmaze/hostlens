#!/usr/bin/env bash
# Run a trusted copy of this script with a separately provisioned verifier.
set -euo pipefail
umask 077
[[ $EUID == 0 && $# == 2 ]] || { echo "usage: sudo install-agent.sh RELEASE_DIR VERSION" >&2; exit 1; }
case "$(uname -m)" in
  x86_64|amd64) arch=amd64 ;;
  arm64|aarch64) arch=arm64 ;;
  *) exit 1 ;;
esac
bin=/usr/local/bin/hostlens
cfg=/etc/hostlens/agent.yaml
current=0.0.0
install -d -m 0700 /etc/hostlens
if [[ -f $cfg ]]; then
  [[ -x $bin ]] || { echo "Missing previous binary" >&2; exit 1; }
  current=$("$bin" -version | awk '{print $2}')
  [[ $current == v* ]] || exit 1
fi
work=$(mktemp -d /usr/local/bin/.hostlens-install.XXXXXX)
trap 'find "$work" -type f -delete; rmdir "$work"' EXIT
for name in manifest.json manifest.sig hostlens-linux-{amd64,arm64}; do
  install -m 600 "$1/$name" "$work/$name"
done
/usr/local/sbin/hostlens-verify "$work" "$2" "$current"
new="$work/hostlens-linux-$arch"
chmod 755 "$new"
"$new" -version
if [[ ! -f $cfg ]]; then
  [[ ! -e $bin ]] || { echo "Refusing to replace an unrelated binary" >&2; exit 1; }
  mv "$new" "$bin"
  echo "Verified. Run the enrollment command from the console."
  exit 0
fi
install -m 0700 "$bin" "$bin.bak"
install -m 0600 "$cfg" "$cfg.pre-migration"
"$new" -config "$cfg" migrate-agent
mv -f "$new" "$bin"
if systemctl restart hostlens-agent && sleep 4 && systemctl is-active --quiet hostlens-agent; then
  echo "Service active. Confirm reconnection in the console before continuing."
else
  install -m 0600 "$cfg.pre-migration" "$cfg"
  install -m 0755 "$bin.bak" "$bin.restore"
  mv -f "$bin.restore" "$bin"
  systemctl restart hostlens-agent
  exit 1
fi
