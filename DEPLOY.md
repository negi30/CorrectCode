# Deploying CorrectCode on Oracle Cloud (Always Free)

## 1. Create the server (in the Oracle Cloud console)
1. Sign up at oracle.com/cloud/free (needs a card for verification; Always Free resources are not charged).
2. **Compute → Instances → Create instance**
   - Image: **Ubuntu 22.04 or 24.04**
   - Shape: **Ampere (VM.Standard.A1.Flex)**, 2 OCPU / 12 GB RAM is plenty (free up to 4 / 24)
   - If it says "out of capacity", try again later or pick another availability domain.
   - Add your SSH public key (`cat ~/.ssh/id_ed25519.pub`, or let Oracle generate one and download it).
3. Copy the instance's **public IP**.

## 2. Open ports 80 and 443 in the cloud firewall
**Networking → Virtual Cloud Networks → your VCN → Security Lists → Default → Add Ingress Rules**
- Source `0.0.0.0/0`, TCP, destination port `80`
- Source `0.0.0.0/0`, TCP, destination port `443`

## 3. Install and start (on the server)
```bash
ssh ubuntu@<PUBLIC_IP>
git clone https://github.com/<your-username>/isolated-code-judge.git
cd isolated-code-judge
./scripts/server-setup.sh
exit                      # log out so the docker group applies
ssh ubuntu@<PUBLIC_IP>
cd isolated-code-judge && make up
```
Open `http://<PUBLIC_IP>`.

## 4. Updating later
```bash
ssh ubuntu@<PUBLIC_IP> 'cd isolated-code-judge && git pull && make up'
```

## Tips
- Keep SSH (port 22) limited to your own IP in the Security List if you can.
- Anyone with the link can run code. Rate limiting and the sandbox protect the server, but consider a password (nginx basic auth) if you share it widely.
- Next steps: a free domain + HTTPS (Caddy or certbot), and GitHub Actions auto-deploy over SSH.
