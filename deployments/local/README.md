# Local deployment

`omnigate.service` is a systemd **user** unit template for a source
install. Adjust the paths to match your setup, then:

```sh
mkdir -p ~/.config/systemd/user
cp deployments/local/omnigate.service ~/.config/systemd/user/
systemctl --user daemon-reload
systemctl --user enable --now omnigate.service
loginctl enable-linger "$USER"   # start at boot without an active login
```

`scripts/install.sh --systemd-user` generates an equivalent unit with the
concrete `--prefix`, `--config`, and `--data-dir` paths.

See [docs/operations.md](../../docs/operations.md) for backups, updates, and
health checks.
