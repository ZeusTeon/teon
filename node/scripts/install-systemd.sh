#!/bin/sh
set -eu

TEON_INSTALL_HOME=/opt/teon-node
TEON_SERVICE_USER=teon
while [ "$#" -gt 0 ]; do
    case "$1" in
        --home) TEON_INSTALL_HOME=$2; shift 2 ;;
        --user) TEON_SERVICE_USER=$2; shift 2 ;;
        *) echo "Usage: install-systemd.sh [--home /absolute/teon-node] [--user account]" >&2; exit 2 ;;
    esac
done
if [ "$(id -u)" -ne 0 ]; then
    echo "Run this one-time installer as root. TEON runs as the selected unprivileged user." >&2
    exit 1
fi
case "$TEON_INSTALL_HOME" in /*) ;; *) echo "An absolute installation path is required." >&2; exit 2 ;; esac
case "$TEON_INSTALL_HOME" in *[!a-zA-Z0-9_./-]*) echo "Unsupported installation path." >&2; exit 2 ;; esac
case "$TEON_SERVICE_USER" in ''|*[!a-zA-Z0-9_-]*|root) echo "An unprivileged service account is required." >&2; exit 2 ;; esac
for file in .env bin/teon-server bin/cometbft scripts/start-server.sh scripts/start-consensus.sh; do
    test -f "$TEON_INSTALL_HOME/$file" || { echo "Missing $TEON_INSTALL_HOME/$file" >&2; exit 1; }
done
if ! id "$TEON_SERVICE_USER" >/dev/null 2>&1; then
    [ "$TEON_SERVICE_USER" = teon ] || { echo "Service user does not exist." >&2; exit 1; }
    useradd --system --no-create-home --home-dir "$TEON_INSTALL_HOME" --shell /usr/sbin/nologin teon
fi
TEON_SERVICE_GROUP=$(id -gn "$TEON_SERVICE_USER")
install -d -o "$TEON_SERVICE_USER" -g "$TEON_SERVICE_GROUP" -m 0700 "$TEON_INSTALL_HOME/data"
chown -R "$TEON_SERVICE_USER:$TEON_SERVICE_GROUP" "$TEON_INSTALL_HOME/data"
chown "$TEON_SERVICE_USER:$TEON_SERVICE_GROUP" "$TEON_INSTALL_HOME/.env"
chmod 0600 "$TEON_INSTALL_HOME/.env"
chmod 0755 "$TEON_INSTALL_HOME/scripts/start-server.sh" "$TEON_INSTALL_HOME/scripts/start-consensus.sh"

# Hand over a node previously started by the ordinary user's launcher.
if [ -f "$TEON_INSTALL_HOME/data/teon-app.pid" ] || [ -f "$TEON_INSTALL_HOME/data/cometbft.pid" ]; then
    runuser -u "$TEON_SERVICE_USER" -- sh "$TEON_INSTALL_HOME/scripts/teon-down.sh"
fi
for role in node consensus; do
    if [ "$role" = node ]; then
        description="TEON application and private HTTP API"
        script=start-server.sh
        dependencies="Wants=teon-consensus.service"
    else
        description="TEON CometBFT consensus and P2P"
        script=start-consensus.sh
        dependencies="Requires=teon-node.service
After=teon-node.service
PartOf=teon-node.service"
    fi
    unit=$(mktemp)
    cat > "$unit" <<EOF
[Unit]
Description=$description
After=network-online.target
Wants=network-online.target
$dependencies

[Service]
Type=simple
User=$TEON_SERVICE_USER
Group=$TEON_SERVICE_GROUP
WorkingDirectory=$TEON_INSTALL_HOME
EnvironmentFile=$TEON_INSTALL_HOME/.env
ExecStart=$TEON_INSTALL_HOME/scripts/$script
Restart=on-failure
RestartSec=5
UMask=0077
NoNewPrivileges=true
PrivateTmp=true
PrivateDevices=true
ProtectSystem=strict
ProtectHome=read-only
ProtectKernelTunables=true
ProtectKernelModules=true
ProtectKernelLogs=true
ProtectControlGroups=true
RestrictSUIDSGID=true
RestrictRealtime=true
LockPersonality=true
CapabilityBoundingSet=
AmbientCapabilities=
RestrictAddressFamilies=AF_INET AF_INET6
ReadWritePaths=$TEON_INSTALL_HOME/data
LimitNOFILE=65536

[Install]
WantedBy=multi-user.target
EOF
    install -o root -g root -m 0644 "$unit" "/etc/systemd/system/teon-$role.service"
    rm -f "$unit"
done
systemctl daemon-reload
systemctl enable --now teon-node.service teon-consensus.service
systemctl --no-pager --full status teon-node.service teon-consensus.service
