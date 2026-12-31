import { customElement } from "@yukino.js/lit-jsx";
import { Link } from "@yukino.js/lit-jsx/community";
import { AtomElement } from "@/components/base";
import { Icon } from "@/components/icon";
import {
  EmptyState,
  MobileLabel,
  PageHeader,
  StatusBadge,
  TaskTypeBadge,
  formatDuration,
  formatTime,
} from "@/components/ui";
import {
  apiErrorMessage,
  execFilterAtom,
  executionsAtom,
  refreshExecutions,
  showToast,
  store,
} from "@/store/atoms";

const statusOptions = [
  { value: "", label: "All statuses" },
  { value: "pending", label: "Pending" },
  { value: "queued", label: "Queued" },
  { value: "running", label: "Running" },
  { value: "succeeded", label: "Succeeded" },
  { value: "failed", label: "Failed" },
  { value: "cancelled", label: "Cancelled" },
];

const typeOptions = [
  { value: "", label: "All types" },
  { value: "scheduled", label: "Scheduled" },
  { value: "condition", label: "Condition" },
  { value: "manual", label: "Manual" },
];

@customElement("executions-page")
export class ExecutionsPage extends AtomElement {
  protected override setupWatches(): void {
    this.watch(executionsAtom);
    this.watch(execFilterAtom);
  }

  protected override loadData(): void {
    refreshExecutions().catch((err) =>
      showToast("error", apiErrorMessage(err)),
    );
  }

  private applyFilter(partial: {
    taskType?: string;
    status?: string;
    page?: number;
  }) {
    const filter = store.get(execFilterAtom);
    refreshExecutions({
      ...filter,
      ...(partial.taskType !== undefined ? { taskType: partial.taskType } : {}),
      ...(partial.status !== undefined ? { status: partial.status } : {}),
      ...(partial.page !== undefined ? { page: partial.page } : {}),
      ...(partial.taskType !== undefined || partial.status !== undefined
        ? { page: 1 }
        : {}),
    }).catch((err) => showToast("error", apiErrorMessage(err)));
  }

  render() {
    const page = store.get(executionsAtom);
    const filter = store.get(execFilterAtom);
    const totalPages = Math.max(1, Math.ceil(page.total / filter.pageSize));

    return (
      <div yukino-sentry-view="executions">
        <PageHeader
          title="Executions"
          subtitle="History of every task run and its report"
          actions={
            <button
              type="button"
              class="btn min-h-10 gap-2 rounded-lg border-base-300 bg-base-100 btn-sm"
              yukino-sentry-ev="executions-refresh"
              yukino-sentry-msg="Refresh executions"
              onClick={() => this.loadData()}
            >
              <Icon name="refresh-cw" class="h-3.5 w-3.5" />
              Refresh
            </button>
          }
        />

        <div class="mb-4 flex flex-wrap items-center gap-2">
          <select
            aria-label="Task type"
            class="select w-full sm:w-48"
            yukino-sentry-ev="executions-filter-type"
            yukino-sentry-msg="Filter executions by task type"
            onChange={(e: Event) =>
              this.applyFilter({
                taskType: (e.target as HTMLSelectElement).value,
              })
            }
          >
            {typeOptions.map((o) => (
              <option value={o.value} selected={filter.taskType === o.value}>
                {o.label}
              </option>
            ))}
          </select>
          <select
            aria-label="Execution status"
            class="select w-full sm:w-48"
            yukino-sentry-ev="executions-filter-status"
            yukino-sentry-msg="Filter executions by status"
            onChange={(e: Event) =>
              this.applyFilter({
                status: (e.target as HTMLSelectElement).value,
              })
            }
          >
            {statusOptions.map((o) => (
              <option value={o.value} selected={filter.status === o.value}>
                {o.label}
              </option>
            ))}
          </select>
          <span class="ml-auto text-xs text-base-content/65">
            {page.total} total
          </span>
        </div>

        <div class="card bg-base-100 shadow-xs ring-1 ring-base-300">
          <div class="overflow-x-auto">
            <table class="table max-md:block md:[&_td]:py-5">
              <thead class="bg-base-200/60 max-md:sr-only">
                <tr class="text-xs font-semibold text-base-content/70">
                  <th>ID</th>
                  <th>Task</th>
                  <th>Type</th>
                  <th>Status</th>
                  <th>Fire Time</th>
                  <th>Duration</th>
                  <th>Tools/Tokens</th>
                  <th></th>
                </tr>
              </thead>
              <tbody class="max-md:block">
                {page.items.map((exec) => (
                  <tr class="hover:bg-primary/3 max-md:grid max-md:grid-cols-2 max-md:gap-3 max-md:p-4 max-md:[&_.btn]:min-h-10 max-md:[&>td]:min-w-0 max-md:[&>td]:p-0 max-md:[&>td]:wrap-anywhere max-md:[&>td:last-child]:col-span-2 max-md:[&>td:nth-child(2)]:col-span-2">
                    <td class="font-mono text-xs">
                      <MobileLabel label="ID" />#{exec.id}
                    </td>
                    <td class="min-w-45">
                      <MobileLabel label="Task" />
                      <div class="max-w-60 truncate font-medium">
                        {exec.task_name}
                      </div>
                      <div
                        class="mt-0.5 max-w-60 truncate font-mono text-[11px] text-base-content/65"
                        title={exec.fire_key}
                      >
                        {exec.fire_key}
                      </div>
                    </td>
                    <td>
                      <MobileLabel label="Type" />
                      <TaskTypeBadge type={exec.task_type} />
                    </td>
                    <td>
                      <MobileLabel label="Status" />
                      <StatusBadge status={exec.status} />
                    </td>
                    <td class="text-xs text-base-content/70">
                      <MobileLabel label="Fire Time" />
                      {formatTime(exec.fire_at)}
                    </td>
                    <td class="text-xs text-base-content/70">
                      <MobileLabel label="Duration" />
                      {formatDuration(exec.started_at, exec.finished_at)}
                    </td>
                    <td class="text-xs text-base-content/70">
                      <MobileLabel label="Tools/Tokens" />
                      {exec.tool_calls} calls /{" "}
                      {(
                        exec.tokens_prompt + exec.tokens_output
                      ).toLocaleString()}
                    </td>
                    <td class="text-right">
                      <Link
                        to={`/executions/${exec.id}`}
                        className="btn gap-1 rounded-lg btn-ghost btn-xs"
                        yukino-sentry-ev="execution-open"
                        yukino-sentry-msg={exec.task_name}
                        yukino-sentry-execution-id={String(exec.id)}
                      >
                        Details
                        <Icon name="chevron-right" class="h-3 w-3" />
                      </Link>
                    </td>
                  </tr>
                ))}
                {page.items.length === 0 ? (
                  <tr>
                    <td
                      colspan={8}
                      class="py-12 text-center text-sm text-base-content/65"
                    >
                      <EmptyState
                        icon="history"
                        title="No executions match the filter"
                      />
                    </td>
                  </tr>
                ) : null}
              </tbody>
            </table>
          </div>

          <div class="flex items-center justify-between border-t border-base-300 px-4 py-2.5">
            <button
              type="button"
              class="btn rounded-lg btn-ghost btn-xs"
              disabled={filter.page <= 1}
              yukino-sentry-ev="executions-prev-page"
              yukino-sentry-msg="Previous page"
              onClick={() => this.applyFilter({ page: filter.page - 1 })}
            >
              <Icon name="chevron-left" class="h-3 w-3" />
              Previous
            </button>
            <span class="text-xs text-base-content/60">
              {filter.page} / {totalPages}
            </span>
            <button
              type="button"
              class="btn rounded-lg btn-ghost btn-xs"
              disabled={filter.page >= totalPages}
              yukino-sentry-ev="executions-next-page"
              yukino-sentry-msg="Next page"
              onClick={() => this.applyFilter({ page: filter.page + 1 })}
            >
              Next
              <Icon name="chevron-right" class="h-3 w-3" />
            </button>
          </div>
        </div>
      </div>
    );
  }
}

declare global {
  interface HTMLElementTagNameMap {
    "executions-page": ExecutionsPage;
  }
}
