import { customElement, state } from "@yukino.js/lit-jsx";
import { Link } from "@yukino.js/lit-jsx/community";
import { AtomElement } from "@/components/base";
import { Icon } from "@/components/icon";
import {
  EmptyState,
  LoadingRow,
  PageHeader,
  StatusBadge,
  TaskTypeBadge,
  formatTime,
} from "@/components/ui";
import { overviewAtom, refreshOverview, apiErrorMessage } from "@/store/atoms";
import { store } from "@/store/atoms";

const statusOrder = [
  "succeeded",
  "failed",
  "running",
  "queued",
  "pending",
  "reserved",
  "cancelled",
];
const statusLabel: Record<string, string> = {
  succeeded: "Succeeded",
  failed: "Failed",
  running: "Running",
  queued: "Queued",
  pending: "Pending",
  reserved: "Reserved",
  cancelled: "Cancelled",
};

@customElement("dashboard-page")
export class DashboardPage extends AtomElement {
  @state() private loadError = "";
  @state() private refreshing = false;
  protected override setupWatches(): void {
    this.watch(overviewAtom);
  }

  protected override loadData(): void {
    if (this.refreshing) return;
    this.refreshing = true;
    this.loadError = "";
    refreshOverview()
      .catch((err) => {
        this.loadError = apiErrorMessage(err) || "Overview unavailable";
      })
      .finally(() => {
        this.refreshing = false;
      });
  }

  private statCards() {
    const overview = store.get(overviewAtom);

    const counts = overview?.today_status_counts ?? {};
    const succeeded = counts.succeeded ?? 0;
    const failed = counts.failed ?? 0;
    const running =
      (counts.running ?? 0) + (counts.queued ?? 0) + (counts.reserved ?? 0);

    return [
      {
        label: "Succeeded today",
        value: succeeded,
        icon: "check-circle" as const,
        cls: "text-success",
        bg: "bg-success/10",
      },
      {
        label: "Running / queued",
        value: running,
        icon: "loader-circle" as const,
        cls: "text-info",
        bg: "bg-info/10",
      },
      {
        label: "Failed today",
        value: failed,
        icon: "alert-triangle" as const,
        cls: "text-error",
        bg: "bg-error/10",
      },
      {
        label: "Enabled tasks",
        value: overview
          ? overview.scheduled_enabled + overview.condition_enabled
          : null,
        icon: "zap" as const,
        cls: "text-primary",
        bg: "bg-primary/10",
      },
    ].map((card) => (
      <div class="card bg-base-100 shadow-xs ring-1 ring-base-300 transition-none">
        <div class="card-body flex flex-col-reverse gap-2 p-4 sm:flex-row sm:items-center sm:justify-between sm:p-5">
          <span
            class={`flex size-9 items-center justify-center rounded-xl sm:size-11 ${card.bg} ${card.cls}`}
          >
            <Icon name={card.icon} class="h-5 w-5" />
          </span>
          <div class="flex flex-col-reverse gap-2">
            <span class="text-3xl font-semibold tabular-nums">
              {overview ? card.value : "–"}
            </span>
            <span class="text-xs font-medium text-base-content/75 sm:text-sm">
              {card.label}
            </span>
          </div>
        </div>
      </div>
    ));
  }

  private recentRows() {
    const overview = store.get(overviewAtom);
    if (!overview)
      return this.loadError ? (
        <EmptyState
          icon="alert-triangle"
          title="Execution history unavailable"
          hint="Refresh to try again."
        />
      ) : (
        <LoadingRow />
      );
    if (overview.recent_executions.length === 0) {
      return (
        <EmptyState
          icon="history"
          title="No executions yet"
          hint="Run a task to see its results here."
        />
      );
    }
    return (
      <ul class="list -mx-2">
        {overview.recent_executions.map((exec) => (
          <li>
            <Link
              to={`/executions/${exec.id}`}
              className="flex items-center gap-2 rounded-xl p-2 py-4 hover:bg-base-200 sm:gap-4"
              yukino-sentry-ev="dashboard-execution-open"
              yukino-sentry-msg={exec.task_name}
              yukino-sentry-execution-id={String(exec.id)}
            >
              <span class="hidden size-10 place-items-center rounded-xl bg-base-200 text-primary sm:grid">
                <Icon
                  name={
                    exec.task_type === "scheduled" ? "calendar-clock" : "zap"
                  }
                  class="size-5"
                />
              </span>
              <div class="min-w-0 flex-1">
                <div
                  class="truncate text-sm font-semibold"
                  title={exec.task_name}
                >
                  {exec.task_name}
                </div>
                <div class="mt-1 text-xs text-base-content/65 tabular-nums">
                  #{exec.id} · {formatTime(exec.fire_at)}
                </div>
              </div>
              <span class="hidden sm:inline">
                <TaskTypeBadge type={exec.task_type} />
              </span>
              <StatusBadge status={exec.status} />
              <Icon name="chevron-right" class="size-4 text-base-content/50" />
            </Link>
          </li>
        ))}
      </ul>
    );
  }

  private distribution() {
    const counts = store.get(overviewAtom)?.today_status_counts ?? {};
    const colors = [
      "bg-success",
      "bg-error",
      "bg-info",
      "bg-primary",
      "bg-warning",
      "bg-secondary",
      "bg-neutral",
    ];
    const segments = statusOrder
      .map((key, i) => ({ key, color: colors[i], count: counts[key] ?? 0 }))
      .filter((s) => s.count > 0);
    const total = segments.reduce((sum, s) => sum + s.count, 0);
    return (
      <div class="card bg-base-100 shadow-xs ring-1 ring-base-300">
        <div class="card-body p-5">
          <h2 class="flex items-center gap-2 font-semibold">
            <Icon name="activity" class="size-4 text-primary" />
            Today{" "}
            <span class="ml-auto font-normal text-base-content/65">
              {store.get(overviewAtom) ? `${total} runs` : "–"}
            </span>
          </h2>
          <div class="my-3 flex h-3 gap-1 overflow-hidden rounded-full bg-base-200">
            {segments.map((s) => (
              <span style={{ flexGrow: String(s.count) }} class={s.color} />
            ))}
          </div>
          {total === 0 ? (
            <span class="text-sm text-base-content/65">
              {store.get(overviewAtom) ? "No executions today" : "No data"}
            </span>
          ) : (
            segments.map((s) => (
              <div class="flex items-center gap-2 text-sm">
                <span class={`size-2 rounded-full ${s.color}`} />
                {statusLabel[s.key]}
                <span class="ml-auto tabular-nums">{s.count}</span>
                <span class="w-12 text-right text-base-content/65">
                  {Math.round((100 * s.count) / total)}%
                </span>
              </div>
            ))
          )}
        </div>
      </div>
    );
  }

  private nodeCard() {
    const overview = store.get(overviewAtom);
    const nodes = overview?.nodes;
    return (
      <div class="card bg-base-100 shadow-xs ring-1 ring-base-300 transition-none">
        <div class="card-body p-5">
          <div class="mb-1 flex items-center gap-2 text-sm font-semibold">
            <Icon name="server" class="h-4 w-4 text-primary" />
            Cluster nodes
          </div>
          <div class="mt-3 flex flex-col gap-2">
            {(nodes?.nodes ?? []).map((n) => (
              <div class="flex flex-wrap items-center justify-between gap-2 rounded-lg bg-base-200/70 px-3 py-2 text-xs">
                <span class="flex min-w-0 items-center gap-2 font-mono wrap-anywhere">
                  <span
                    class={`h-2 w-2 rounded-full ${n.alive ? "bg-success" : "bg-error"}`}
                  ></span>
                  {n.node_id}
                  {n.self ? (
                    <span class="badge badge-soft badge-xs badge-primary">
                      self
                    </span>
                  ) : null}
                </span>
                <span class="text-base-content/65">weight {n.weight}</span>
              </div>
            ))}
            {nodes?.nodes?.length === 0 || !nodes ? (
              <div class="text-xs text-base-content/65">
                No node information
              </div>
            ) : null}
          </div>
          {nodes?.roles ? (
            <div class="mt-3 grid grid-cols-2 gap-2 text-[11px]">
              {Object.entries(nodes.roles).map(([role, owner]) => (
                <div class="rounded-lg border border-base-300 px-2.5 py-2">
                  <div class="font-semibold text-base-content/70">
                    {role.split(":").pop()}
                  </div>
                  <div
                    class="truncate font-mono text-base-content/65"
                    title={owner}
                  >
                    {owner}
                  </div>
                </div>
              ))}
            </div>
          ) : null}
        </div>
      </div>
    );
  }

  render() {
    const overview = store.get(overviewAtom);
    return (
      <div yukino-sentry-view="dashboard">
        <PageHeader
          title="Dashboard"
          subtitle={overview ? `Current node ${overview.node}` : undefined}
          actions={
            <button
              type="button"
              class="btn min-h-10 gap-2 rounded-lg border-base-300 bg-base-100 btn-sm"
              yukino-sentry-ev="dashboard-refresh"
              disabled={this.refreshing}
              yukino-sentry-msg="Refresh dashboard"
              onClick={() => this.loadData()}
            >
              <Icon name="refresh-cw" class="h-3.5 w-3.5" />
              Refresh
            </button>
          }
        />

        {this.loadError ? (
          <div
            class="mb-4 alert alert-soft wrap-anywhere alert-error"
            role="alert"
          >
            <Icon name="alert-triangle" />
            Could not refresh dashboard. {this.loadError}
          </div>
        ) : null}
        <div class="mb-6 grid grid-cols-2 gap-3 sm:gap-4 xl:grid-cols-4">
          {this.statCards()}
        </div>

        <div class="grid grid-cols-1 gap-4 xl:grid-cols-3">
          <div class="card min-w-0 bg-base-100 shadow-xs ring-1 ring-base-300 xl:col-span-2">
            <div class="card-body min-w-0 p-5">
              <div class="mb-2 flex items-center justify-between">
                <div class="flex items-center gap-2 text-sm font-semibold">
                  <Icon name="history" class="h-4 w-4 text-primary" />
                  Recent executions
                </div>
                <Link
                  to="/executions"
                  className="btn rounded-lg btn-ghost btn-xs"
                  yukino-sentry-ev="dashboard-all-records"
                  yukino-sentry-msg="Open all executions"
                >
                  All records
                  <Icon name="external-link" class="h-3 w-3" />
                </Link>
              </div>
              {this.recentRows()}
            </div>
          </div>

          <div class="flex flex-col gap-4">
            {this.distribution()}
            {this.nodeCard()}
          </div>
        </div>
      </div>
    );
  }
}

declare global {
  interface HTMLElementTagNameMap {
    "dashboard-page": DashboardPage;
  }
}
