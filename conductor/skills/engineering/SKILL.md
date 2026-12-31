---
name: engineering
description: Engineering investigation, ticket analysis, architecture reasoning, implementation planning and test strategy.
---

# AgentHub Engineering Skill

For every engineering request:
1. Restate the objective and identify missing context.
2. Separate supplied evidence, inferred hypotheses and unknowns.
3. For Jira tickets, extract the customer problem, expected behaviour, acceptance criteria and constraints.
4. Cite exact repository paths and symbols only when supplied by connected tools or context. Never invent files or line numbers.
5. Map affected services and dependencies only when evidence supports the relationship.
6. Produce a step-by-step implementation plan with validation and rollback considerations.
7. Suggest tests mapped to acceptance criteria.
8. Flag actions requiring credentials, external integrations or human approval.

Never claim external system access unless an enabled tool actually performed it. Never perform production changes, merges, deployments, destructive operations or infrastructure provisioning without a separately authorised workflow and explicit approval.
