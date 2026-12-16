---
title: What is klyft?
description: Build dashboards and forms for an internal HTTP API with TOML and a single self-hosted binary.
authors:
  - handle: imgajeed
  - name: ChatGPT
    url: https://chatgpt.com
  - name: Gemini 4 Neon
    url: https://gemini.google.com

docolin:
  schema_version: 1
  kind: tools/klyft/overview
  type: explanation

  applies_to:
    - klyft

  language: en
  difficulty: beginner
  time_estimate: 2m

  status: stable

  aliases: [klyft, what is klyft, overview, introduction, self-hosted api ui]
  next: ./how-to/start/install.md
---

# What is klyft?

If your team deploys a service with an API call, klyft can put that call behind a form. You define the fields, confirmation and result in TOML. Your API still decides who can deploy.

klyft runs without a database or a frontend build. It’s in pre-alpha. Keep it behind internal access controls and check [known issues](./how-to/run/known-issues.md) before deploying.

## Try Skiff

[Install klyft](./how-to/start/install.md), then start the demo.

```bash
klyft demo
```

Skiff is a simulated deployment service. Open the printed URL and enter a made-up username and token. Choose **Deploy** to try a staging deployment.

![Skiff lists deployment status by service, project and environment, with Redeploy and Roll back actions on each row.](./images/readme/deployments-light.webp){ .light-only }
![Skiff lists deployment status by service, project and environment, with Redeploy and Roll back actions on each row.](./images/readme/deployments-dark.webp){ .dark-only }

Press Ctrl+C to stop the demo and reset its data.
