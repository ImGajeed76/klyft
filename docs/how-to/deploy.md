---
title: Build a two-step deploy flow
description: Connect two forms, review the deployment target and run migrations only when the user requests them.
authors:
  - handle: imgajeed
  - name: ChatGPT
    url: https://chatgpt.com
  - name: Gemini 4 Neon
    url: https://gemini.google.com

docolin:
  schema_version: 1
  kind: tools/klyft/how-to/deploy
  type: how-to

  applies_to:
    - klyft

  language: en
  difficulty: beginner
  time_estimate: 6m

  status: stable

  aliases: [deploy, multi-step, wizard, klyft, steps, submit, review]
  prev: ./dependent-choices.md
  next: ./poll-a-long-operation.md
---

# Build a two-step deploy flow

Open `klyfts/deploy.toml` in the [running Skiff example](../tutorial/overview.md). The file already contains both steps and the requests that run after review.

The Project form returns an ID. `pass` sends it to the Target form to [load the matching environments](./dependent-choices.md).

The first submit deploys the selected version and [returns the ID and one-time key](./copy-results.md). The second runs only when the user selects **Run migrations after deploying**.

```toml title="klyfts/deploy.toml" linenums="1" hl_lines="12 27"
title = "Deploy"
icon = "rocket"
copy = ["Deployment ID"]

[[step]]
title = "Project"
form = "./project"

[[step]]
title = "Target"
form = "./target"
pass = ["project"]

[button]
label = "Deploy"
icon = "rocket"

[[submit]]
use = "./deploy"
pass = ["project", "environment", "service", "version"]

  [submit.once]
  "API key" = "api_key"

[[submit]]
use = "./run-migrations"
disabled = "{{ !migrate }}"
pass = ["project", "environment"]

[meta]
title = "Deploy {{ service }} to {{ project }}/{{ environment }}"
Project = "{{ project }}"
Service = "{{ service }}"
Environment = "{{ environment }}"
Version = "{{ version }}"
"Deployment ID" = "{{ deployment_id }}"
```

## Check the review

```bash
klyft verify ./skiff
klyft apply ./skiff
```

Open **Deploy**, select **Atlas** and click **Next**. Choose **Staging**, select `worker`, enter `7d41e09` and turn on migrations. Choose **Next** to check the target on **Review**.

![The Review step shows the Atlas project, staging environment, worker service and version before deployment.](../images/deploy/review-light.webp){ .light-only }
![The Review step shows the Atlas project, staging environment, worker service and version before deployment.](../images/deploy/review-dark.webp){ .dark-only }

Click **Deploy** to start the simulated deployment. Each request appears on the progress screen.
