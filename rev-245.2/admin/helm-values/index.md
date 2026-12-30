# Helm values examples

Example values files from `rev-245.2:production/helm/goscape/`.

## single-binary-values.yaml

```yaml
---
# Run ondemand + world + login + friends + hiscore in one StatefulSet.
# (The account portal, the game website, the developer portal, the event feed
# and the player data API are off unless switched on; see the chart README.)
deploymentMode: SingleBinary

singleBinary:
  replicas: 1
  resources:
    requests:
      cpu: 500m
      memory: 512Mi
  extraEnv:
    - name: GOMEMLIMIT
      value: "900MiB"

persistence:
  enabled: true
  size: 5Gi

service:
  type: ClusterIP
```

## management-values.yaml

```yaml
---
# Central management: login + friends + hiscore (no world). Worlds dial this release.
deploymentMode: Management

management:
  replicas: 1
  resources:
    requests:
      cpu: 250m
      memory: 256Mi

persistence:
  enabled: true
  size: 5Gi

service:
  type: ClusterIP
```

## world-values.yaml

```yaml
---
# A single world server (ondemand + world) that dials the central management release.
# Install once per world with a distinct release name and goscape.node.id.
deploymentMode: World

goscape:
  node:
    id: 1
  # Point these at your Management release's Service (see its NOTES output):
  loginServerAddress: ""    # e.g. goscape-mgmt:2004
  friendsServerAddress: ""  # e.g. goscape-mgmt:2005

world:
  replicas: 1
  resources:
    requests:
      cpu: 500m
      memory: 512Mi

service:
  type: ClusterIP
```
