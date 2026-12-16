export type Server = {
  id: string;
  name: string;
  host: string;
  sshPort: number;
  sshUser: string;
  sshPassword: string;
  sshPrivateKey?: string;
  sshKeyPassphrase?: string;
  x: number;
  y: number;
  role?: string;
};

export type User = {
  id: string;
  name: string;
  password: string;
  link: string;
  active?: boolean;
};
export type Edge = { id: string; source: string; target: string };
export type ServerServiceStatus = {
  serverId: string;
  running: boolean;
  version?: string;
  latestVersion?: string;
  versionCurrent?: boolean;
  error?: string;
  nextServerId?: string;
  nextLatencyMs?: number;
  nextPingError?: string;
};
export type RouteServiceStatus = {
  routeId: string;
  running: number;
  total: number;
  servers: ServerServiceStatus[];
  entryLatencyMs?: number;
  entryPingError?: string;
};

export type Route = {
  id: string;
  index: number;
  name: string;
  mapServers: Server[];
  deployedServers?: Server[];
  users: User[];
  edges: Edge[];
  sni: string;
  port: number;
  entryDomain?: string;
  chainKey: string;
  certificate: string;
  certificateKey: string;
  certificateLifetime?: string;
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
};

export type AppState = {
  installSource?: string;
  serverVersion?: string;
  servers: Server[];
  mapServers: Server[];
  deployedServers?: Server[];
  users: User[];
  edges: Edge[];
  routes: Route[];
  activeRouteId: string;
  sni: string;
  port: number;
  entryDomain: string;
  chainKey: string;
  certificate: string;
  certificateKey: string;
  certificateLifetime?: string;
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
  knownHosts: Record<string, string>;
};

export type VaultStatus = {
  locked: boolean;
  needsSetup: boolean;
  hasData: boolean;
  error: string;
};

export const emptyState: AppState = {
  servers: [],
  mapServers: [],
  users: [],
  edges: [],
  routes: [],
  activeRouteId: "",
  sni: "",
  port: 22033,
  entryDomain: "",
  chainKey: "",
  certificate: "",
  certificateKey: "",
  logLevel: "warn",
  obfsType: "",
  obfsPassword: "",
  relayTransport: "udp",
  chainMode: "udp-relay",
  cascadeDomainPatterns: "",
  cascadeSNIPatterns: "",
 cascadeRuleSources: "https://github.com/kyoresuas/ru-direct/releases/latest/download/ru-full.amnezia.json\nhttps://raw.githubusercontent.com/daviddt369/ru-not-ru-domain/main/rule-set/ru-all.json\nhttps://raw.githubusercontent.com/yularzhi/geosite_russia/release/geosite.dat",
 cascadeRefreshHours: 6,
  cascadeWarpEnabled: false,
  disableServerPing: false,
  knownHosts: {},
};
