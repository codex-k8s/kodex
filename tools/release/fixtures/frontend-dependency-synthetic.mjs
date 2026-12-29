// Общая исходная конфигурация для перехода кэша через мастер и командную строку.
export const image = `docker.io/library/node:24-alpine@sha256:${"1".repeat(64)}`;
const releaseID = "22222222-2222-4222-8222-222222222222";
export function fixture(root = "/tmp/frontend-fixture") {
  const old = `${root}/old`,
    next = `${root}/next`,
    identity = "3".repeat(64);
  const cachePath = `${root}/cache/frontend-v1/${identity}/node_modules`;
  const volumes = [
    [
      "dev-frontend-source",
      `${old}/services/staff/control-center`,
      "Directory",
      "/workspace/services/staff/control-center",
    ],
    [
      "dev-node-modules",
      `${root}/cache/frontend-v1/${"4".repeat(64)}/node_modules`,
      "Directory",
      "/workspace/services/staff/control-center/node_modules",
    ],
    [
      "dev-frontend-runner",
      `${old}/tools/dev/run-frontend.sh`,
      "File",
      "/workspace/tools/dev/run-frontend.sh",
    ],
    [
      "dev-frontend-identity",
      `${old}/tools/dev/frontend-cache-identity.sh`,
      "File",
      "/workspace/tools/dev/frontend-cache-identity.sh",
    ],
  ];
  const deployment = {
    apiVersion: "apps/v1",
    kind: "Deployment",
    metadata: {
      name: "staff-control-center",
      namespace: "kodex-system",
      uid: "11111111-1111-4111-8111-111111111111",
      resourceVersion: "10",
      generation: 1,
      labels: {
        "app.kubernetes.io/part-of": "kodex",
        "kodex.dev/local-profile": "hot-reload",
      },
    },
    spec: {
      replicas: 1,
      strategy: {
        type: "RollingUpdate",
        rollingUpdate: { maxUnavailable: 0, maxSurge: 1 },
      },
      template: {
        metadata: {
          annotations: {
            "kubectl.kubernetes.io/default-container": "staff-control-center",
            "kodex.dev/frontend-drain-profile": "1",
          },
        },
        spec: {
          terminationGracePeriodSeconds: 45,
          containers: [
            {
              name: "staff-control-center",
              image,
              command: ["/workspace/tools/dev/run-frontend.sh"],
              args: [],
              workingDir: "/workspace/services/staff/control-center",
              lifecycle: { preStop: { sleep: { seconds: 10 } } },
              env: [{ name: "KODEX_DEV_NODE_IMAGE", value: image }],
              volumeMounts: volumes.map(([name, , , mountPath]) => ({
                name,
                mountPath,
                readOnly: true,
              })),
            },
          ],
          volumes: volumes.map(([name, path, type]) => ({
            name,
            hostPath: { path, type },
          })),
        },
      },
    },
    status: {
      observedGeneration: 1,
      replicas: 1,
      updatedReplicas: 1,
      availableReplicas: 1,
    },
  };
  const source = { path: next, revision: "a".repeat(40) },
    previousSource = { path: old, revision: "b".repeat(40) };
  const cache = {
    path: cachePath,
    source: next,
    revision: source.revision,
    identity,
    image,
    manifestsSHA256: "c".repeat(64),
  };
  return { deployment, source, previousSource, cache, releaseID };
}
