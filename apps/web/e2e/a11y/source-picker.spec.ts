import { expect, test } from "@playwright/test"
import { workbookDetail, workbookId } from "./fixtures/data"
import { installMocks, runAxe } from "./helpers"

// A scan sends the ticked sources, and repeating the same scan reuses its column.
test("the source picker scans the chosen sources and sets the repeat", async ({ page }) => {
  await installMocks(page, "light")
  const sent: { method: string; path: string; body: unknown }[] = []
  const detail = structuredClone(workbookDetail) as any
  detail.workbook.refresh_policy = { enabled: false, on_signal: ["funding"] }
  await page.route((url) => url.pathname === `/api/workbooks/${workbookId}`, (route) => route.fulfill({ json: detail }))
  await page.route((url) => url.pathname.startsWith(`/api/workbooks/${workbookId}/sources`) ||
    url.pathname === `/api/workbooks/${workbookId}/refresh-policy`, (route) => {
    const request = route.request()
    const path = new URL(request.url()).pathname.replace(`/api/workbooks/${workbookId}`, "")
    const body = request.postDataJSON()
    sent.push({ method: request.method(), path, body })
    if (path === "/sources") {
      const column = { id: "src1", type: "source", width: 160, ...body }
      detail.workbook.columns_config.push(column)
      return route.fulfill({ json: { column } })
    }
    if (path === "/refresh-policy") detail.workbook.refresh_policy = body
    return route.fulfill({ json: { status: "queued" } })
  })
  await page.goto(`/workbooks/${workbookId}`)
  await page.getByRole("button", { name: "More", exact: true }).click()
  await page.getByRole("button", { name: "Source Engine", exact: true }).click()
  const panel = page.getByRole("dialog", { name: "Source Engine" })
  await expect(panel.getByRole("checkbox", { name: "Hacker News launches" })).toBeChecked()
  await expect(panel.getByRole("checkbox", { name: "Web search" })).not.toBeChecked()
  await panel.getByRole("checkbox", { name: "ReplyNodes company database" }).click()
  await panel.getByLabel("Find").fill("new AI agent startups")
  await panel.getByLabel("Repeat").selectOption("daily")
  await expect(panel.getByText("Up to about 141 ReplyNodes credits per scan.")).toBeVisible()
  const serious = (await runAxe(page)).filter((v) => v.impact === "serious" || v.impact === "critical")
  expect(serious).toEqual([])

  const scan = panel.getByRole("button", { name: "Scan now" })
  await scan.click()
  await expect.poll(() => sent.length).toBe(3)
  expect(sent).toEqual([
    { method: "POST", path: "/sources", body: { name: "Source", icp: { description: "new AI agent startups" },
      channels: { explicit_sources: ["hackernews"] }, target_rows: 10 } },
    { method: "POST", path: "/sources/src1/run", body: null },
    { method: "PUT", path: "/refresh-policy", body: { enabled: true, interval: "daily", on_signal: ["funding"] } },
  ])
  await expect(scan).toBeEnabled()
  await expect.poll(async () => {
    if (sent.length === 3) await scan.click()
    return sent.length
  }).toBe(4)
  expect(sent[3].path).toBe("/sources/src1/run")
})
