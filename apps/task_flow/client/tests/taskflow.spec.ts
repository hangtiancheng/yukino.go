import { test, expect } from "@playwright/test";

test("navigation, light DOM and responsive workspace", async ({ page }) => {
  const errors: string[] = [];
  page.on("pageerror", (error) => errors.push(error.message));
  await page.goto("/");
  await expect(
    page.getByRole("heading", { name: "Dashboard", exact: true }),
  ).toBeVisible();
  for (const [label, path] of [
    ["Scheduled tasks", "/scheduled"],
    ["Condition tasks", "/conditions"],
    ["Executions", "/executions"],
    ["Risk records", "/records"],
    ["Cluster monitor", "/monitor"],
  ]) {
    await page.getByRole("link", { name: label, exact: true }).click();
    await expect(page).toHaveURL(new RegExp(`${path}$`));
    await expect(
      page.locator('nav [aria-current="page"]'),
    ).toHaveAccessibleName(label);
    await expect(
      page.getByRole("heading", { name: label, exact: true }),
    ).toBeVisible();
  }
  expect(
    await page.locator("app-shell").evaluate((element) => element.shadowRoot),
  ).toBeNull();
  await page.setViewportSize({ width: 390, height: 844 });
  await page.getByRole("link", { name: "Dashboard", exact: true }).click();
  await expect(
    page.getByRole("heading", { name: "Dashboard", exact: true }),
  ).toBeVisible();
  expect(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= window.innerWidth,
    ),
  ).toBeTruthy();
  expect(errors).toEqual([]);
});

test("execution links keep the shell, filters and browser history", async ({
  page,
}) => {
  const item = {
    id: 42,
    task_name: "Route test",
    task_type: "scheduled",
    status: "failed",
    fire_at: new Date().toISOString(),
    tokens_prompt: 0,
    tokens_output: 0,
  };
  await page.route("**/api/v1/executions?*", (route) =>
    route.fulfill({
      json: { data: { items: [item], total: 1, page: 1, page_size: 15 } },
    }),
  );
  await page.route("**/api/v1/executions/42", (route) =>
    route.fulfill({ json: { data: item } }),
  );
  await page.route("**/api/v1/executions/42/report", (route) =>
    route.fulfill({ body: "Execution report" }),
  );
  await page.goto("/executions?from=test");
  const shell = page.locator("app-shell");
  await shell.evaluate((node) => node.setAttribute("data-test-mounted", "yes"));
  const filter = page.locator("select").nth(1);
  await filter.selectOption("failed");
  const details = page.getByRole("link", { name: "Details" });
  await expect(details).toHaveAttribute("yukino-sentry-execution-id", "42");
  await details.click();
  await expect(page).toHaveURL(/\/executions\/42$/);
  await expect(page.locator(".report-body")).toContainText("Execution report");
  await expect(page.locator('nav [aria-current="page"]')).toHaveAccessibleName(
    "Executions",
  );
  await page.goBack();
  await expect(page).toHaveURL(/\/executions\?from=test$/);
  await expect(filter).toHaveValue("failed");
  await page.goForward();
  await expect(page.locator("execution-detail-page")).toContainText(
    "Route test",
  );
  await expect(shell).toHaveAttribute("data-test-mounted", "yes");
  await page.reload();
  await expect(page.locator(".report-body")).toContainText("Execution report");
  await page.getByRole("link", { name: "Back to executions" }).click();
  await expect(page).toHaveURL(/\/executions$/);
});

test("unknown paths and invalid execution IDs show the fallback", async ({
  page,
}) => {
  await page.goto("/executions-extra");
  await expect(page.getByText("Page not found")).toBeVisible();
  await expect(page.locator('nav [aria-current="page"]')).toHaveCount(0);
  await page.goto("/executions/invalid");
  await expect(page.getByText("Page not found")).toBeVisible();
  await page.getByRole("link", { name: "Back to dashboard" }).click();
  await expect(page.getByRole("heading", { name: "Dashboard" })).toBeVisible();
});

test("@live unsafe record stays text and produces a durable condition execution", async ({
  page,
}) => {
  await page.goto("/records");
  const title = `Browser audit ${Date.now()}`;
  await page.getByLabel("Title", { exact: true }).fill(title);
  await page
    .getByLabel("Content", { exact: true })
    .fill(
      '<img src=x onerror="window.__xss=1"><script>window.__xss=1</script>',
    );
  const response = page.waitForResponse(
    (response) =>
      response.url().endsWith("/api/v1/risk-records") &&
      response.request().method() === "POST",
  );
  await page
    .getByRole("button", { name: "Insert record", exact: true })
    .click();
  const result = await response;
  expect(result.ok()).toBeTruthy();
  const payload = await result.json();
  expect(payload.data.event_delivery).toBe("durable");
  await page.reload();
  await expect(page.getByText(title, { exact: true })).toBeVisible();
  expect(
    await page.evaluate(() => Reflect.get(window, "__xss")),
  ).toBeUndefined();
  await expect
    .poll(
      async () => {
        const response = await page.request.get(
          "/api/v1/executions?task_type=condition&page_size=200",
        );
        const executions = (await response.json()).data.items;
        return executions.some((execution: { trigger_info: string }) =>
          execution.trigger_info.includes(title),
        );
      },
      { timeout: 15000 },
    )
    .toBeTruthy();
});

test("@live task editor persists changes and a repeated manual key creates one run", async ({
  page,
}) => {
  await page.goto("/scheduled");
  await page.getByRole("button", { name: "New task", exact: true }).click();
  const dialog = page.getByRole("dialog", { name: "Task editor" });
  const name = `Browser schedule ${Date.now()}`;
  await dialog.getByLabel("Task name", { exact: true }).fill(name);
  await dialog
    .getByLabel("Prompt", { exact: true })
    .fill(
      "Count database tables using mysql_tool, then write the required report sections.",
    );
  await dialog.getByLabel("Enabled", { exact: true }).uncheck();
  const created = page.waitForResponse(
    (response) =>
      response.url().endsWith("/api/v1/scheduled-tasks") &&
      response.request().method() === "POST",
  );
  await dialog.getByRole("button", { name: "Create", exact: true }).click();
  const response = await created;
  expect(response.ok()).toBeTruthy();
  const task = (await response.json()).data;
  try {
    await expect(dialog).not.toBeVisible();
    const row = page.getByRole("row").filter({ hasText: name });
    await expect(row).toBeVisible();
    await row.getByRole("button", { name: "Edit", exact: true }).click();
    await dialog
      .getByLabel("Description", { exact: true })
      .fill("Updated in the browser");
    await dialog.getByRole("button", { name: "Save", exact: true }).click();
    await expect(row).toContainText("Updated in the browser");
    await row.getByRole("button", { name: "Edit", exact: true }).click();
    await dialog.getByLabel("Description", { exact: true }).fill("");
    await dialog.getByRole("button", { name: "Save", exact: true }).click();
    await expect(row).not.toContainText("Updated in the browser");
    const responses = await Promise.all(
      Array.from({ length: 16 }, () =>
        page.request.post(`/api/v1/scheduled-tasks/${task.id}/trigger`, {
          headers: { "Idempotency-Key": name },
        }),
      ),
    );
    const ids = await Promise.all(
      responses.map(async (response) => {
        expect(response.ok()).toBeTruthy();
        return (await response.json()).data.execution_id;
      }),
    );
    expect(new Set(ids).size).toBe(1);
    const executions = await page.request.get(
      `/api/v1/executions?task_type=manual&task_id=${task.id}`,
    );
    expect((await executions.json()).data.total).toBe(1);
  } finally {
    await page.request.delete(`/api/v1/scheduled-tasks/${task.id}`);
  }
});

test("@live a retry of the latest sample keeps its original record", async ({
  request,
}) => {
  const tasks = await request.get("/api/v1/condition-tasks");
  const task = (await tasks.json()).data.find(
    (row: { table_name: string }) => row.table_name === "risk_records",
  );
  const key = `sample-${Date.now()}`;
  const sample = async () => {
    const created = await request.post("/api/v1/risk-records", {
      data: { title: key, content: "Sample record" },
    });
    expect(created.ok()).toBeTruthy();
    const response = await request.post(
      `/api/v1/condition-tasks/${task.id}/test`,
      {
        headers: { "Idempotency-Key": key },
        data: { record_id: 0 },
      },
    );
    expect(response.ok()).toBeTruthy();
    return (await response.json()).data;
  };
  const first = await sample();
  const retry = await sample();
  expect(retry.record_id).toBe(first.record_id);
  expect(retry.execution_id).toBe(first.execution_id);
});

test("late execution responses cannot replace a newer filter", async ({
  page,
}) => {
  let release!: () => void;
  const gate = new Promise<void>((resolve) => {
    release = resolve;
  });
  await page.route("**/api/v1/executions?*", async (route) => {
    const status = new URL(route.request().url()).searchParams.get("status");
    if (!status) await gate;
    const item = {
      id: 1,
      task_name: status || "Old result",
      task_type: "scheduled",
      status: status || "pending",
      fire_at: new Date().toISOString(),
      tokens_prompt: 0,
      tokens_output: 0,
    };
    await route.fulfill({
      json: { data: { items: [item], total: 1, page: 1, page_size: 15 } },
    });
  });
  const initial = page.waitForRequest("**/api/v1/executions?*");
  await page.goto("/executions");
  const url = (await initial).url();
  await page.locator("select").nth(1).selectOption("failed");
  await expect(page.locator("tbody")).toContainText("failed");
  const finished = page.waitForResponse(url);
  release();
  await (await finished).finished();
  await page.evaluate(
    () =>
      new Promise<void>((resolve) =>
        requestAnimationFrame(() => requestAnimationFrame(() => resolve())),
      ),
  );
  await expect(page.locator("tbody")).not.toContainText("Old result");
});

test("phone layouts keep every route and execution action in view", async ({
  page,
}) => {
  await page.setViewportSize({ width: 320, height: 640 });
  const item = {
    id: 42,
    task_name: "daily".repeat(32),
    task_type: "scheduled",
    status: "failed",
    fire_at: new Date().toISOString(),
    tokens_prompt: 0,
    tokens_output: 0,
  };
  await page.route("**/api/v1/**", (route) => {
    const path = new URL(route.request().url()).pathname;
    if (path.endsWith("-tasks")) {
      return route.fulfill({
        json: {
          data: [
            {
              id: 42,
              name: item.task_name,
              enabled: true,
              table_name: "risk_records",
              event_type: "INSERT",
              cron_expr: "0 10 * * *",
              timezone: "Asia/Shanghai",
            },
          ],
        },
      });
    }
    if (path.endsWith("/risk-records")) {
      return route.fulfill({
        json: {
          data: {
            items: [
              {
                id: 42,
                title: item.task_name,
                source: "mobile",
                content: "text",
                created_at: item.fire_at,
              },
            ],
            total: 1,
          },
        },
      });
    }
    if (path.endsWith("/report"))
      return route.fulfill({ body: "identifier".repeat(50) });
    if (path.endsWith("/executions/42"))
      return route.fulfill({ json: { data: item } });
    if (path.endsWith("/executions"))
      return route.fulfill({ json: { data: { items: [item], total: 1 } } });
    return route.fulfill({ status: 503, json: { message: "Unavailable" } });
  });
  for (const path of [
    "/",
    "/scheduled",
    "/conditions",
    "/records",
    "/monitor",
    "/executions",
    "/executions/42",
  ]) {
    await page.goto(path);
    await expect(page.locator("nav a")).toHaveCount(6);
    if (["/conditions", "/scheduled", "/records"].includes(path))
      await expect(
        page.getByText(item.task_name, { exact: true }),
      ).toBeVisible();
    if (path === "/executions") {
      const details = page.getByRole("link", { name: "Details" });
      await details.scrollIntoViewIfNeeded();
      await expect(details).toBeInViewport({ ratio: 1 });
    }
    if (path.endsWith("/42"))
      await expect(page.locator(".report-body")).toContainText("identifier");
    expect(
      await page.evaluate(() => document.documentElement.scrollWidth),
      path,
    ).toBeLessThanOrEqual(320);
  }
});

test("theme and task deletion on a narrow screen", async ({ page }) => {
  await page.setViewportSize({ width: 320, height: 640 });
  await page.emulateMedia({ colorScheme: "dark" });
  let deleted = false;
  await page.route("**/api/v1/scheduled-tasks**", (route) => {
    if (route.request().method() === "DELETE") deleted = true;
    return route.fulfill({
      json: {
        data: deleted
          ? []
          : [
              {
                id: 1,
                name: "Daily report",
                enabled: true,
                cron_expr: "0 10 * * *",
                timezone: "UTC",
              },
            ],
      },
    });
  });
  await page.goto("/scheduled");
  await expect(page.locator("html")).toHaveAttribute("data-theme", "dark");
  await page.getByRole("button", { name: "Toggle color theme" }).click();
  await page.reload();
  await expect(page.locator("html")).toHaveAttribute("data-theme", "light");
  const trigger = page.getByRole("button", { name: "Delete Daily report" });
  await trigger.click();
  const dialog = page.getByRole("dialog", { name: "Delete task" });
  await dialog.getByRole("button", { name: "Cancel" }).click();
  await expect(dialog).not.toBeVisible();
  expect(deleted).toBe(false);
  await trigger.click();
  await dialog.getByRole("button", { name: "Delete", exact: true }).click();
  await expect.poll(() => deleted).toBe(true);
  await expect(trigger).not.toBeVisible();
});

test("dashboard recovers from an unavailable overview", async ({ page }) => {
  let offline = true;
  await page.route("**/api/v1/overview", (route) =>
    offline
      ? route.fulfill({ status: 503, json: { message: "Offline" } })
      : route.fulfill({
          json: {
            data: {
              today_status_counts: { succeeded: 3, failed: 1 },
              recent_executions: [],
              node: "test",
              scheduled_enabled: 1,
              condition_enabled: 2,
            },
          },
        }),
  );
  await page.goto("/");
  await expect(page.getByRole("alert")).toContainText(
    "Could not refresh dashboard",
  );
  await expect(page.getByText("0 runs")).toHaveCount(0);
  offline = false;
  await page.getByRole("button", { name: "Refresh" }).click();
  await expect(page.getByText("4 runs")).toBeVisible();
  await expect(page.getByText("75%")).toBeVisible();
  await expect(page.getByRole("alert")).toHaveCount(0);
});
