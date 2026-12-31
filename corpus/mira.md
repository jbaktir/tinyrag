# Mira metadata store

Mira is a metadata store maintained by Priya Nair. Mira is part of Helios. Mira runs in the Harbor region. Mira uses Onyx for full text search.

## Data model

Mira keeps table schemas and job state. Onyx indexes Mira records every minute. Beacon reads statistics from Onyx.
