import type { Edge, Node } from "@xyflow/react";
import type { Edge as RouteEdge, Server } from "../types/app";

export const initialNodes = (servers: Server[]): Node[] =>
  servers.map((server) => ({
    id: server.id,
    position: {
      x: Math.round((server.x ?? 140) / 20) * 20,
      y: Math.round((server.y ?? 140) / 20) * 20,
    },
    data: { server },
    type: "server",
  }));

export function routeSnapshot(
  servers: Server[],
  connections: RouteEdge[],
  settings: {
    sni: string;
    port: number;
    entryDomain: string;
    chainKey: string;
    certificate: string;
    certificateKey: string;
    logLevel?: string;
    obfsType?: string;
    obfsPassword?: string;
    relayTransport?: string;
    chainMode?: string;
    cascadeDomainPatterns?: string;
    cascadeSNIPatterns?: string;
 cascadeRuleSources?: string;
 cascadeRefreshHours?: number;
    cascadeWarpEnabled?: boolean;
    disableServerPing?: boolean;
  },
) {
  return JSON.stringify({
    nodes: servers
      .map((server) => ({
        id: server.id,
        x: Math.round((server.x ?? 0) / 20) * 20,
        y: Math.round((server.y ?? 0) / 20) * 20,
      }))
      .sort((a, b) => a.id.localeCompare(b.id)),
    edges: connections
      .map((edge) => ({ source: edge.source, target: edge.target }))
      .sort((a, b) =>
        `${a.source}:${a.target}`.localeCompare(`${b.source}:${b.target}`),
      ),
    settings: {
      sni: settings.sni,
      port: settings.port,
      entryDomain: settings.entryDomain,
      chainKey: settings.chainKey,
      certificate: settings.certificate,
      certificateKey: settings.certificateKey,
      logLevel: settings.logLevel || "warn",
      obfsType: settings.obfsType || "",
      obfsPassword: settings.obfsPassword || "",
      relayTransport: settings.relayTransport || "udp",
      chainMode: settings.chainMode || "udp-relay",
      cascadeDomainPatterns: settings.cascadeDomainPatterns || "",
      cascadeSNIPatterns: settings.cascadeSNIPatterns || "",
 cascadeRuleSources: settings.cascadeRuleSources ?? "",
 cascadeRefreshHours: settings.cascadeRefreshHours || 6,
      cascadeWarpEnabled: !!settings.cascadeWarpEnabled,
      disableServerPing: !!settings.disableServerPing,
    },
  });
}

export function toRouteEdges(edges: Edge[]): RouteEdge[] {
  return edges.map((edge) => ({
    id: edge.id,
    source: edge.source,
    target: edge.target,
  }));
}
