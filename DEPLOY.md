# Deploying CorrectCode

The full guide is in the README: [Deploy for free with no laptop involved](README.md#deploy-for-free-with-no-laptop-involved).

In short:

1. **Create the server** (Oracle Cloud Always Free, Ubuntu 24.04) and paste [`deploy/server-setup.sh`](deploy/server-setup.sh) as its initialization script.
2. **Open ports 80 and 443** in the VCN's Security List. Keep port 22 limited to what you need: GitHub Actions deploys over it.
3. **Add the GitHub secrets** `DEPLOY_HOST` and `DEPLOY_SSH_KEY`, and replace the pinned SSH host key in `.github/workflows/ci.yml`.
4. **Push to `main`.** GitHub Actions builds, tests, scans and deploys. No source code or build happens on the server.
