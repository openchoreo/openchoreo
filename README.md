> [!NOTE]
> **OpenChoreo is now OpenRiti.** We’re partway through the renaming process. The code still lives in the [openchoreo](https://github.com/openchoreo) GitHub organization and will move to [openriti-platform](https://github.com/openriti-platform) with the v1.4 release in January 2027. Existing installations running OpenChoreo v1.3 or earlier will continue to work.

<div align="left">
  <picture>
    <source
      media="(prefers-color-scheme: dark)"
      srcset="./logo/horizontal/white/openriti-horizontal-white.svg"
    />
    <source
      media="(prefers-color-scheme: light)"
      srcset="./logo/horizontal/black/openriti-horizontal-black.svg"
    />
    <img
      src="./logo/horizontal/black/openriti-horizontal-black.svg"
      alt="OpenRiti"
      width="300"
    />
  </picture>

  <h1 style="font-size: 1.5em;">
    Build your internal developer platform with OpenRiti
    <br/>
    <i>(formerly OpenChoreo)</i>
  </h1>

  <h3>
    OpenRiti is an open-source, self-hostable internal developer platform to run your apps, infrastructure resources and AI agents on Kubernetes
  </h3>
  <ul>
    <li>
      <b>Batteries included, but swappable:</b> CI/CD, GitOps, observability, identity, audit logs, delivery and cost insights and more, replaceable with the tools you already use
    </li>
    <li>
      <b>One control plane, many interfaces:</b> A consistent experience across a Backstage developer portal, CLI, API and MCP servers, all with access controls
    </li>
    <li>
      <b>Developer abstractions and platform building blocks:</b> Kubernetes without the cognitive load for developers, and building blocks for platform engineers to shape their own golden paths
    </li>
    <li>
      <b>Built for humans and agents from the ground up:</b> AI agents that work within the same guardrails as your team, and built-in platform agents for day-to-day operations
    </li>
  </ul>

</div>

OpenRiti is a CNCF Sandbox project

<!-- License & Community -->

[![License](https://img.shields.io/badge/License-Apache%202.0-blue.svg)](https://opensource.org/licenses/Apache-2.0)
[![FOSSA Status](https://app.fossa.com/api/projects/git%2Bgithub.com%2Fopenchoreo%2Fopenchoreo.svg?type=shield)](https://app.fossa.com/projects/git%2Bgithub.com%2Fopenchoreo%2Fopenchoreo?ref=badge_shield)
[![CNCF Sandbox](https://img.shields.io/badge/CNCF-Sandbox-00ADD8?logo=cloud-native-computing-foundation&logoColor=white)](https://www.cncf.io/projects/openchoreo/)
[![Twitter Follow](https://img.shields.io/twitter/follow/openriti?style=social)](https://x.com/openriti)
[![Slack](https://img.shields.io/badge/slack-openriti-blue?logo=slack)](https://openriti.dev/slack/)

<!-- Security & Compliance -->

[![OpenSSF Best Practices](https://www.bestpractices.dev/projects/11819/badge)](https://www.bestpractices.dev/projects/11819)
[![OpenSSF Scorecard](https://api.scorecard.dev/projects/github.com/openchoreo/openchoreo/badge)](https://scorecard.dev/viewer/?uri=github.com/openchoreo/openchoreo)
[![CLOMonitor](https://img.shields.io/endpoint?url=https://clomonitor.io/api/projects/cncf/openchoreo/badge)](https://clomonitor.io/projects/cncf/openchoreo)
[![LFX Health Score](https://insights.linuxfoundation.org/api/badge/health-score?project=openchoreo)](https://insights.linuxfoundation.org/project/openchoreo)

<!-- Build, Quality & Project Info -->

[![Build and Test](https://github.com/openchoreo/openchoreo/actions/workflows/build-and-test.yml/badge.svg?branch=main)](https://github.com/openchoreo/openchoreo/actions/workflows/build-and-test.yml)
[![E2E Tests](https://img.shields.io/github/actions/workflow/status/openchoreo/openchoreo/e2e-gate.yml?branch=main&label=E2E%20Tests)](https://github.com/openchoreo/openchoreo/actions/workflows/e2e-gate.yml)
[![Codecov](https://codecov.io/gh/openchoreo/openchoreo/branch/main/graph/badge.svg)](https://codecov.io/gh/openchoreo/openchoreo)
[![GitHub Release](https://img.shields.io/github/v/release/openchoreo/openchoreo)](https://github.com/openchoreo/openchoreo/releases/latest)
[![GitHub last commit](https://img.shields.io/github/last-commit/openchoreo/openchoreo.svg)](https://github.com/openchoreo/openchoreo/commits/main)
[![GitHub issues](https://img.shields.io/github/issues/openchoreo/openchoreo.svg)](https://github.com/openchoreo/openchoreo/issues)

</div>

## Why OpenRiti?

Kubernetes gives you powerful primitives like Namespaces, Deployments, CronJobs, Services, and NetworkPolicies, but they're too low-level for most developers. Platform engineers end up building the actual platform from scratch: defining higher-level abstractions, wiring together tools for delivery, security and observability, and maintaining all of it as an in-house product.

That means stitching together a developer portal, CI pipelines, GitOps workflows, an observability stack, and access controls and then owning the glue between them indefinitely. The result is a fragile, bespoke system that's expensive to maintain and hard to evolve.

Developers and platform engineers need different things from the same platform. Developers want a simple, self-service experience. Platform engineers want control over what's running underneath. Most DIY platforms end up optimizing for one side at the expense of the other.

## What is OpenRiti?

OpenRiti, now a CNCF Sandbox project, takes a different approach. Instead of giving you a toolkit to assemble your own platform, it provides a complete, open-source developer platform for Kubernetes with abstractions that translate developer intent into platform reality. So platform engineers don't have to reinvent the wheel, and developers get a self-service experience that stays out of their way.

Under the hood, OpenRiti brings together a Backstage-powered developer portal, built-in CI and GitOps, observability, RBAC, and analytics and all of them are organized across dedicated control, CI, data, and observability planes. Platform engineers get a production-ready foundation they can operate and extend, not scaffolding they'll eventually replace.

OpenRiti was originally developed by [Choreo Labs](https://choreolabs.com/) (formerly WSO2), based on its experience building the SaaS internal developer platform WSO2 Choreo, bringing its core ideas to the open-source community. It's not a fork or an open-source dump; it's a complete rewrite based on what we learned from Choreo’s users over the years.

## How does OpenRiti work?

OpenRiti is built around a multi-plane architecture, where each plane handles a distinct concern and operates independently.

<div align="left">
  <img src="./docs/images/openriti-architecture-diagram.webp" alt="OpenRiti Architecture" width="800"/>
</div>
</br>

- The **Experience Plane** is where developers, platform engineers, and SREs interact with the platform: the Backstage-powered OpenRiti Portal (installed by default, and optional), the CLI, GitOps, or AI agents.

- The **Control Plane** sits at the center of OpenRiti. It takes developer intent and platform intent expressed through high-level abstractions like components, endpoints, dependencies, environments, pipelines, and namespaces and translates them into the underlying Kubernetes resources. It also reflects runtime reality back up, so what developers see always matches what's actually running.

- The **Data Plane** is where your workloads run. It is where OpenRiti enforces and guarantees the semantics of those high-level abstractions, such as isolation between projects, traffic policies, and security boundaries. These aren't just configurations; they're guaranteed by the platform.

- The **Observability Plane** feeds the loop with metrics, logs, and tracing, all surfaced through the abstractions your developers already understand.

- The optional **CI Plane** handles builds using cloud native Buildpacks and Argo Workflows by default.

At the center of this is a set of opinionated abstractions. Developers work with components (services, workers, cron jobs, and other types defined as component types), expose functionality through endpoints, and declare dependencies on other endpoints or resources. Platform engineers control what component types are available, what traits can be applied, and how workloads behave, through configuration, not custom code.

The result is a clear separation of concerns: developers express what they want to run, the control plane figures out how to run it, and platform engineers govern the boundaries.

Underpinning all of this is the Platform API. It is a set of Kubernetes CRDs that let platform engineers declaratively define the structure and behavior of the entire platform. Instead of writing custom controllers or glue scripts, you configure organizational boundaries, environments, data planes, deployment pipelines, and observability through familiar Kubernetes-native resources. The Platform API also includes programmable abstractions like ComponentTypes, Traits, and Workflows that let platform teams define golden paths for their developers, encapsulate best practices, and enforce organizational standards. Together, they enable OpenRiti's approach to policy, security, and governance by design.

The diagram below illustrates some of the core concepts of the Platform API and how they relate to each other. It represents one possible platform topology, not a prescribed structure.

<div align="left">
  <img src="./docs/images/platform-topology-overview.png" alt="OpenRiti Platform API" width="800"/>
</div>
</br>

## Getting Started

The easiest way to try OpenRiti is by following the **[Quick Start Guide](https://openriti.dev/docs/getting-started/quick-start-guide/)**. It walks you through setting up OpenRiti using a Dev Container, so you can start experimenting without affecting your local environment.

For a deeper understanding of OpenRiti's architecture, see **[OpenRiti Concepts](https://openriti.dev/docs/category/concepts/)**.

Visit **[Installation Guide](https://openriti.dev/docs/getting-started/try-it-out/on-k3d-locally/)** to learn more about installation methods.

## Demos

- **[Read-only demo](https://console.readonly.demo.openchoreo.wso2.com)** - A hosted read-only demo of OpenRiti with simulated users and traffic
- **[Playground](https://demo.openchoreo.wso2.com)** - A hosted sandbox environment to try the UI, CLI and MCPs in your browser (requires GitHub login)

## Samples

Explore hands-on examples to help you configure and deploy your applications using OpenRiti.

- **[Platform Configuration](./samples/platform-config/)** – Set up deployment pipelines and environments.
- **[Deploy from Source](./samples/from-source/)** – Deploy services and web apps from source code.
- **[Deploy from Image](./samples/from-image/)** – Deploy pre-built container images.

Check out the **[Samples Directory](./samples/)** for more details.

## Join the Community & Contribute

We’d love for you to be part of OpenRiti's journey!
Whether you’re fixing a bug, improving documentation, or suggesting new features, every contribution counts.

- **[Contributor Guide](./docs/contributors/README.md)** – Learn how to get started.
- **[Report an Issue](https://github.com/openchoreo/openchoreo/issues)** – Help us improve OpenRiti.
- **[Join our Slack](https://openriti.dev/slack/)** – Be part of the community.

The OpenChoreo community meeting takes place every 4 weeks on [Thursday at 9:00am Pacific Time](https://zoom-lfx.platform.linuxfoundation.org/meetings/openchoreo?view=list).

We’re excited to have you onboard!

## Roadmap

We maintain a public roadmap as a GitHub project board to share what we’re building and when we expect to deliver it.

The [OpenRiti Roadmap](https://github.com/orgs/openchoreo/projects/4/views/2) lists completed milestones and upcoming plans.

## License

OpenRiti is licensed under Apache 2.0. See the **[LICENSE](./LICENSE)** file for full details.

[![FOSSA Status](https://app.fossa.com/api/projects/git%2Bgithub.com%2Fopenchoreo%2Fopenchoreo.svg?type=large)](https://app.fossa.com/projects/git%2Bgithub.com%2Fopenchoreo%2Fopenchoreo?ref=badge_large)
