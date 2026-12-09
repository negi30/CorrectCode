#!/usr/bin/env bash
# One-time setup for a fresh Ubuntu server (Oracle Cloud Always Free, ARM or x86).
# Run ON THE SERVER from inside the cloned repo:  ./scripts/server-setup.sh
set -euo pipefail

echo "==> Installing Docker"
if ! command -v docker >/dev/null; then
  curl -fsSL https://get.docker.com | sudo sh
  sudo usermod -aG docker "$USER"
fi
sudo apt-get install -y make

echo "==> Opening ports 80/443 in the OS firewall"
# Oracle's Ubuntu images ship iptables rules that block everything except SSH,
# even after you open the ports in the cloud Security List.
sudo iptables -I INPUT 6 -m state --state NEW -p tcp --dport 80 -j ACCEPT
sudo iptables -I INPUT 6 -m state --state NEW -p tcp --dport 443 -j ACCEPT
sudo apt-get install -y iptables-persistent
sudo netfilter-persistent save

echo "==> Creating .env with a random database password"
if [ ! -f .env ]; then
  cp .env.example .env
  sed -i "s/^POSTGRES_PASSWORD=.*/POSTGRES_PASSWORD=$(openssl rand -hex 24)/" .env
  sed -i "s/^HTTP_PORT=.*/HTTP_PORT=80/" .env
fi

echo ""
echo "Done. Log out and back in (so the docker group applies), then run:  make up"
