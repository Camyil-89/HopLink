import { desktop } from "../../wailsjs/go/models";
import type { DayRow, ProcessDayRow } from "./statsPeriod";

export type UserTrafficRow = {
  id: string;
  in: number;
  out: number;
  days: DayRow[];
};

export type ProcessStat = {
  current: { rssKB: number; cpuPct: number };
  days: ProcessDayRow[];
};

export type RuleStat = {
 total: number; domains: number; ips: number; keywords: number; regexps: number;
 duplicates: number; sources: number; ipIndexBytes: number; pending: boolean;
 appliedAt: string; checkedAt: string; nextCheckAt: string; lastError: string;
};

export type HopStat = {
 cached: boolean;
 sampledAt: string;
  serverId: string;
  serverHost: string;
  serverName: string;
  serviceDir: string;
  statsPath: string;
  missing: boolean;
  error: string;
  stats: {
    total: { in: number; out: number };
    days: DayRow[];
    users: UserTrafficRow[];
    process?: ProcessStat;
 rules?: RuleStat;
  };
};

function num(v: unknown): number {
  const n = Number(v);
  return Number.isFinite(n) ? n : 0;
}

export function normalizeHop(row: unknown): HopStat {
  const h = desktop.RouteHopStats.createFrom(row);
  const raw = (row ?? {}) as Record<string, unknown>;
  const srcStats = (raw.stats ?? {}) as Record<string, unknown>;
  const totalSrc = (srcStats.total ?? {}) as Record<string, unknown>;
  const daysSrc = Array.isArray(srcStats.days) ? srcStats.days : [];
  const usersSrc = Array.isArray(srcStats.users) ? srcStats.users : [];
  const ruleSrc = (srcStats.rules ?? null) as Record<string, unknown> | null;
 const procSrc = (srcStats.process ?? null) as Record<string, unknown> | null;
  const procCurrent = (procSrc?.current ?? {}) as Record<string, unknown>;
  const procDaysSrc = Array.isArray(procSrc?.days) ? procSrc.days : [];

  return {
    cached: Boolean(raw.cached),
 sampledAt: String(raw.sampledAt ?? ""),
 serverId: h.serverId ?? "",
    serverHost: h.serverHost ?? "",
    serverName: h.serverName ?? "",
    serviceDir: h.serviceDir ?? "",
    statsPath: h.statsPath ?? "",
    missing: Boolean(h.missing),
    error: typeof h.error === "string" ? h.error : "",
    stats: {
 rules: ruleSrc ? {
 total:num(ruleSrc.total),domains:num(ruleSrc.domains),ips:num(ruleSrc.ips),keywords:num(ruleSrc.keywords),regexps:num(ruleSrc.regexps),duplicates:num(ruleSrc.duplicates),sources:num(ruleSrc.sources),ipIndexBytes:num(ruleSrc.ipIndexBytes),pending:Boolean(ruleSrc.pending),appliedAt:String(ruleSrc.appliedAt??""),checkedAt:String(ruleSrc.checkedAt??""),nextCheckAt:String(ruleSrc.nextCheckAt??""),lastError:String(ruleSrc.lastError??"")
 }:undefined,
      total: { in: num(totalSrc.in), out: num(totalSrc.out) },
      days: daysSrc.map((d) => {
        const day = d as Record<string, unknown>;
        return {
          date: String(day.date ?? ""),
          in: num(day.in),
          out: num(day.out),
        };
      }),
      users: usersSrc.map((u) => {
        const user = u as Record<string, unknown>;
        const uDays = Array.isArray(user.days) ? user.days : [];
        return {
          id: String(user.id ?? ""),
          in: num(user.in),
          out: num(user.out),
          days: uDays.map((d) => {
            const day = d as Record<string, unknown>;
            return {
              date: String(day.date ?? ""),
              in: num(day.in),
              out: num(day.out),
            };
          }),
        };
      }),
      process: procSrc
        ? {
            current: {
              rssKB: num(procCurrent.rssKB),
              cpuPct: num(procCurrent.cpuPct),
            },
            days: procDaysSrc.map((d) => {
              const day = d as Record<string, unknown>;
              const rss = (day.rssKB ?? {}) as Record<string, unknown>;
              const cpu = (day.cpuPct ?? {}) as Record<string, unknown>;
              return {
                date: String(day.date ?? ""),
                rssLastKB: num(rss.last),
                rssMaxKB: num(rss.max),
                cpuAvg: num(cpu.avg),
                cpuMax: num(cpu.max),
              };
            }),
          }
        : undefined,
    },
  };
}

export function fmtKB(v: number) {
  if (v >= 1024 * 1024) {
    return `${(v / (1024 * 1024)).toFixed(2)} ГБ`;
  }
  if (v >= 1024) {
    return `${(v / 1024).toFixed(1)} МБ`;
  }
  return `${v} КБ`;
}

export function fmtPct(v: number) {
  return `${v.toFixed(1)}%`;
}