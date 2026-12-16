// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { storeSpaceApi, type AuditLogItem } from "../api";
import { AuditLogManagement } from "./AuditLogManagement";

const row = (summary: string, actorDisplayName = "目标甲", userEmail = "", action = "monitor.live_view"): AuditLogItem => ({
  actorDisplayName, userEmail, action, summary, userId: null, result: "success", createdAt: "", entityType: "", externalOrgId: "",
});

describe("historical audit operator queries", () => {
  let root: Root;
  let container: HTMLDivElement;
  const toast = vi.fn();
  beforeEach(() => {
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
    container = document.createElement("div");
    root = createRoot(container);
    vi.spyOn(storeSpaceApi, "listUsers").mockResolvedValue([]);
  });
  afterEach(async () => {
    await act(async () => root.unmount());
    vi.useRealTimers();
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
    toast.mockClear();
  });

  async function mount(logs: AuditLogItem[], invalidPage = 0) {
    let latest = "";
    // Simulate an older service returning 20 rows even when a larger batch is requested.
    const list = vi.spyOn(storeSpaceApi, "listAuditLogs").mockImplementation(async (_, end, __, action, page = 1) => {
      latest ||= end;
      const rows = end === latest ? logs.filter(item => !action || item.action === action) : [];
      return { items: page === invalidPage ? [] : rows.slice((page - 1) * 20, page * 20), page, pageSize: 20, total: rows.length };
    });
    await act(async () => root.render(<AuditLogManagement onToast={toast} />));
    return list;
  }
  async function choose(label: string) {
    await act(async () => container.querySelector<HTMLButtonElement>(".operator-select-trigger")!.click());
    const option = [...container.querySelectorAll<HTMLElement>("[role=option]")].find(el => el.textContent?.includes(label));
    expect(option, label).toBeDefined();
    await act(async () => option!.click());
  }
  async function click(label: string) {
    await act(async () => [...container.querySelectorAll("button")].find(el => el.textContent === label)!.click());
  }
  const summaries = () => [...container.querySelectorAll("tbody td:nth-child(5)")].map(el => el.textContent);

  it("uses the Shanghai calendar day before 08:00", async () => {
    vi.useFakeTimers({ toFake: ["Date"] });
    vi.setSystemTime(new Date("2026-12-15T16:30:00Z"));
    const list = await mount([]);
    expect(list.mock.calls[0].slice(0, 2)).toEqual(["2026-12-10", "2026-12-16"]);
  });

  it("finds candidates that first occur on page 61 and returns matches on both sides of the boundary", async () => {
    const logs = [row("首条"), ...Array(1198).fill(row("其他", "乙")), row("1200"), row("1201"), row("1202", "尾页独有")];
    await mount(logs);
    await choose("目标甲");
    await click("查询");
    expect(summaries()).toEqual(["首条", "1200", "1201"]);
    await choose("尾页独有");
    await click("查询");
    expect(summaries()).toEqual(["1202"]);
  });
  it("disambiguates historical emails and applies action before result pagination", async () => {
    const list = await mount([row("同名", "甲", "b@example.invalid"), row("回放", "甲", "a@example.invalid", "monitor.playback_view"),
      ...Array.from({length: 21}, (_, i) => row(String(i), "甲", "A@example.invalid"))]);
    await choose("a@example.invalid");
    const select = container.querySelector("select")!;
    await act(async () => { select.value = "monitor.live_view"; select.dispatchEvent(new Event("change", { bubbles: true })); });
    list.mockClear();
    await click("查询");
    expect(list.mock.calls.every(call => call[3] === "monitor.live_view")).toBe(true);
    expect(summaries()).toEqual(Array.from({length: 20}, (_, i) => String(i)));
    await click("下一页");
    expect(summaries()).toEqual(["20"]);
  });
  it("does not present partial results as complete when the service drops a page", async () => {
    await mount(Array(21).fill(row("不能显示")), 2);
    await choose("目标甲");
    await click("查询");
    expect(toast).toHaveBeenCalled();
    expect(summaries()).toEqual([]);
    expect(container.querySelector("tbody")?.textContent).toContain("重试");
  });
});
