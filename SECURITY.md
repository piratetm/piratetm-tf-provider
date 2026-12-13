# Security Policy

## Reporting a vulnerability

Please do not report security issues in public GitHub issues or pull requests.

Open a support ticket in the PirateTM customer area (Support → New ticket) marked as a security report, with a
description of the issue, the affected versions and, if possible, the steps to reproduce it. We answer within a few working days and keep you informed until the fix is released.

## Handling secrets

* Never put an API token into a configuration file that is committed: use the `PIRATETM_TOKEN` environment variable.
* The Terraform state holds passwords, kubeconfigs, VPN configurations and S3 secret keys. Store it in an encrypted,
  access-controlled backend.
* If a token leaked, revoke it at once in the customer area (Profile → API tokens).
