exec ./caddy run --adapter caddyfile --config - <<'EOF'
{
  log default {
    format filter {
      request>remote_ip delete
      request>client_ip delete
      request>headers delete
    }
  }
}
{$DOMAIN} {
  reverse_proxy 127.0.0.1:18742
}
EOF

