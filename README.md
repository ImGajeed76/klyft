# klyft

Define dashboards and forms for your HTTP API in TOML and serve them from a
single self-hosted binary. Authorization stays in your API.

[Documentation on Docolin](https://docolin.com/imgajeed/klyft) · [Skiff example](examples/skiff)

## Try it

With Go 1.26.5 or newer, install klyft and launch the Skiff demo.

```bash
go install github.com/ImGajeed76/klyft/cmd/klyft@latest
klyft demo
```

Open the URL in your terminal and enter a made-up username and API token.
Choose **Deploy** to try deploying a service to staging. Skiff runs locally
with a simulated API. Press Ctrl+C to stop the demo and clear its data.

Each screenshot links to its TOML file.

<p>
  <a href="examples/skiff/views/deployments.toml"><picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/images/readme/deployments-dark.webp">
    <img src="docs/images/readme/deployments-light.webp" width="73%" alt="Skiff dashboard showing deployment status, filters, and rollback actions. View the dashboard TOML file."></picture></a>
  <a href="examples/skiff/forms/target.toml"><picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/images/readme/target-dark.webp">
    <img src="docs/images/readme/target-light.webp" width="25%" alt="Mobile view of the Skiff deployment form set to the worker service and staging environment. View the form TOML file."></picture></a>
</p>

## Connect your API

```bash
klyft init dashboard
cd dashboard
```

Point `base_url` under `[api]` in `klyft.toml` to your API. Then open
`views/overview.toml`, swap `/services` for any GET endpoint that returns a
JSON array, and update the table columns to match the fields on each item.

```bash
klyft verify
klyft serve
```

Pre-alpha · [Apache 2.0](LICENSE)
