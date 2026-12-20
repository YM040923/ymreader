#!/usr/bin/env python3
"""Retired unified-work deployment: offline preview only. See docs/INSTALL.md."""

import argparse
from dataclasses import dataclass


PRODUCTION_PORT = 6680
EXAMPLE_HOST = "unified-work.invalid"
ALLOWED_REMOTE_ROOT = "<isolated-test-root>/ymreader-unified-work-clean"
CONFIRMATION_TOKEN = f"ymreader-unified-work-clean@{EXAMPLE_HOST}:17680"


@dataclass(frozen=True)
class DeploymentPlan:
    host: str = EXAMPLE_HOST
    port: int = 17680
    image: str = "ymreader:unified-work-clean"
    container: str = "ymreader-unified-work-clean"
    remote_root: str = ALLOWED_REMOTE_ROOT


def validate_plan(plan: DeploymentPlan) -> None:
    if plan.port == PRODUCTION_PORT:
        raise ValueError("production port 6680 is permanently forbidden")
    if plan != DeploymentPlan():
        raise ValueError("only the fixed isolated example plan is allowed")


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__, allow_abbrev=False)
    parser.add_argument("--execute", action="store_true", help="retired; always rejected")
    parser.add_argument("--confirm-target", help="legacy confirmation; cannot enable deployment")
    args = parser.parse_args()
    plan = DeploymentPlan()
    validate_plan(plan)
    if args.execute and args.confirm_target != CONFIRMATION_TOKEN:
        parser.error("--execute requires exact --confirm-target; deployment retired. See docs/INSTALL.md")
    if args.execute or args.confirm_target is not None:
        parser.error("deployment retired even with confirmation. See docs/INSTALL.md")

    print("OFFLINE PLAN ONLY: deployment retired. See docs/INSTALL.md")
    print(f"Example: {plan.host}:{plan.port}; production port 6680 forbidden")
    print(f"Image: {plan.image}; container: {plan.container}")
    for source, target in (("data", "/data"), ("cache", "/app/.cache"),
                           ("comics", "/app/comics"), ("novels", "/app/novels")):
        print(f"Bind: {plan.remote_root}/{source} -> {target}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
