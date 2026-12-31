# Orbit queue rules

Orbit queues tenant jobs every night. Orbit tenant jobs run in the Harbor region.

## Nightly cap

Orbit tenant jobs are limited to 1000 per night. The nightly cap does not apply to internal maintenance jobs.

## Retry rule

Orbit retries failed tenant jobs every night. Orbit retries tenant jobs after a failed run.

## Retry condition

Orbit retries tenant jobs only when the failure is a timeout. Orbit does not retry a tenant job with bad input.

## Maintenance rule

Orbit maintenance jobs run every Sunday. Orbit maintenance jobs check queue state each week.

## Maintenance exception

Orbit maintenance jobs do not run on a holiday. The Sunday window moves to Monday when a holiday falls on Sunday.
