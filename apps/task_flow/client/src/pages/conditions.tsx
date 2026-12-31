import { customElement, state } from "@yukino.js/lit-jsx";
import { AtomElement } from "@/components/base";
import { Icon } from "@/components/icon";
import {
  confirmDeletion,
  EmptyState,
  MobileLabel,
  PageHeader,
} from "@/components/ui";
import { api, type ConditionTask } from "@/api/client";
import {
  apiErrorMessage,
  conditionTasksAtom,
  refreshCondition,
  refreshOverview,
  showToast,
  store,
} from "@/store/atoms";

interface FormState {
  id: number | null;
  name: string;
  description: string;
  table_name: string;
  prompt: string;
  model: string;
  enabled: boolean;
}

const emptyForm: FormState = {
  id: null,
  name: "",
  description: "",
  table_name: "risk_records",
  prompt: "",
  model: "",
  enabled: true,
};

@customElement("conditions-page")
export class ConditionsPage extends AtomElement {
  @state() private form: FormState | null = null;
  @state() private busy = false;
  @state() private running = new Set<number>();
  @state() private testRecordId = "";

  protected override setupWatches(): void {
    this.watch(conditionTasksAtom);
  }

  protected override loadData(): void {
    refreshCondition().catch((err) => showToast("error", apiErrorMessage(err)));
  }

  private patch(partial: Partial<FormState>) {
    if (this.form) this.form = { ...this.form, ...partial };
  }

  private async submit() {
    const form = this.form;
    if (!form || this.busy) return;
    this.busy = true;
    try {
      const payload = {
        name: form.name,
        description: form.description,
        table_name: form.table_name,
        prompt: form.prompt,
        model: form.model,
        enabled: form.enabled,
      };
      if (form.id === null) {
        await api.createCondition(payload);
        showToast("success", "Condition task created");
      } else {
        await api.updateCondition(form.id, payload);
        showToast("success", "Condition task updated");
      }
      this.form = null;
      await refreshCondition();
    } catch (err) {
      showToast("error", apiErrorMessage(err));
    } finally {
      this.busy = false;
    }
  }

  private async removeTask(task: ConditionTask) {
    if (!(await confirmDeletion(this, task.name))) return;
    try {
      await api.deleteCondition(task.id);
      showToast("success", "Deleted");
      await refreshCondition();
    } catch (err) {
      showToast("error", apiErrorMessage(err));
    }
  }

  private async toggle(task: ConditionTask, enabled: boolean) {
    try {
      await api.updateCondition(task.id, { enabled });
      await refreshCondition();
    } catch (err) {
      showToast("error", apiErrorMessage(err));
    }
  }

  private async testRun(task: ConditionTask) {
    if (this.running.has(task.id)) return;
    this.running = new Set(this.running).add(task.id);
    try {
      const recordId = this.testRecordId
        ? Number(this.testRecordId)
        : undefined;
      if (
        recordId !== undefined &&
        (!Number.isSafeInteger(recordId) || recordId < 1)
      ) {
        showToast("error", "Enter a positive record ID or leave it empty");
        return;
      }
      const resp = await api.testCondition(task.id, recordId);
      showToast(
        "success",
        `Started audit execution #${resp.execution_id} (record #${resp.record_id})`,
      );
      refreshOverview().catch(() => undefined);
    } catch (err) {
      showToast("error", apiErrorMessage(err));
    } finally {
      const remaining = new Set(this.running);
      remaining.delete(task.id);
      this.running = remaining;
    }
  }

  private formModal() {
    const form = this.form;
    if (!form) return null;
    return (
      <div class="modal modal-open z-40 bg-base-200/70 p-4 backdrop-blur-sm">
        <div
          class="card modal-box max-h-[calc(100dvh-2rem)] w-full max-w-2xl overflow-y-auto bg-base-100 p-0 shadow-xl"
          role="dialog"
          aria-modal="true"
          aria-label="Task editor"
        >
          <div class="card-body gap-4 p-4 sm:p-6">
            <div class="flex items-center justify-between">
              <h3 class="text-lg font-semibold">
                {form.id === null ? "New task" : `Edit task #${form.id}`}
              </h3>
              <button
                type="button"
                aria-label="Close task editor"
                class="btn btn-circle rounded-lg btn-ghost btn-sm"
                onClick={() => (this.form = null)}
              >
                <Icon name="x-circle" class="h-4 w-4" />
              </button>
            </div>

            <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <label class="flex flex-col gap-1.5">
                <div class="text-xs text-base-content/70">
                  <span class="text-xs">Task name</span>
                </div>
                <input
                  class="input w-full input-md"
                  value={form.name}
                  onInput={(e: Event) =>
                    this.patch({ name: (e.target as HTMLInputElement).value })
                  }
                />
              </label>
              <label class="flex flex-col gap-1.5">
                <div class="text-xs text-base-content/70">
                  <span class="text-xs">Watched table</span>
                </div>
                <input
                  class="input w-full font-mono input-md"
                  value={form.table_name}
                  onInput={(e: Event) =>
                    this.patch({
                      table_name: (e.target as HTMLInputElement).value,
                    })
                  }
                />
              </label>
            </div>

            <label class="flex flex-col gap-1.5">
              <div class="text-xs text-base-content/70">
                <span class="text-xs">Description</span>
              </div>
              <input
                class="input w-full input-md"
                value={form.description}
                onInput={(e: Event) =>
                  this.patch({
                    description: (e.target as HTMLInputElement).value,
                  })
                }
              />
            </label>

            <label class="flex flex-col gap-1.5">
              <div class="text-xs text-base-content/70">
                <span class="text-xs">Prompt</span>
              </div>
              <textarea
                value={form.prompt}
                class="textarea min-h-36 w-full text-sm"
                onInput={(e: Event) =>
                  this.patch({
                    prompt: (e.target as HTMLTextAreaElement).value,
                  })
                }
              />
            </label>

            <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <label class="flex flex-col gap-1.5">
                <div class="text-xs text-base-content/70">
                  <span class="text-xs">Model</span>
                </div>
                <input
                  class="input w-full input-md"
                  value={form.model}
                  onInput={(e: Event) =>
                    this.patch({ model: (e.target as HTMLInputElement).value })
                  }
                />
              </label>
              <label class="flex cursor-pointer items-center gap-2 self-end pb-2">
                <input
                  type="checkbox"
                  class="toggle toggle-primary toggle-sm"
                  checked={form.enabled}
                  onChange={(e: Event) =>
                    this.patch({
                      enabled: (e.target as HTMLInputElement).checked,
                    })
                  }
                />
                <span class="text-sm">Enabled</span>
              </label>
            </div>

            <div class="mt-2 card-actions justify-end">
              <button
                type="button"
                class="btn rounded-lg btn-ghost btn-sm"
                yukino-sentry-ev="conditions-form-cancel"
                yukino-sentry-msg="Cancel condition task form"
                onClick={() => (this.form = null)}
              >
                Cancel
              </button>
              <button
                type="button"
                class={`btn min-h-10 rounded-lg btn-soft btn-primary btn-sm ${this.busy ? "loading" : ""}`}
                yukino-sentry-ev="conditions-form-submit"
                yukino-sentry-msg={
                  form.id === null
                    ? "Create condition task"
                    : "Save condition task"
                }
                yukino-sentry-task-id={
                  form.id === null ? "new" : String(form.id)
                }
                onClick={() => this.submit()}
              >
                {form.id === null ? "Create" : "Save"}
              </button>
            </div>
          </div>
        </div>
      </div>
    );
  }

  render() {
    const tasks = store.get(conditionTasksAtom);
    return (
      <div yukino-sentry-view="condition-tasks">
        <PageHeader
          title="Condition tasks"
          subtitle="Tasks triggered by inserts into a watched table"
          actions={
            <button
              type="button"
              class="btn min-h-10 gap-1 rounded-lg btn-soft btn-primary btn-sm"
              yukino-sentry-ev="conditions-create-open"
              yukino-sentry-msg="Open new condition task form"
              onClick={() => (this.form = { ...emptyForm })}
            >
              <Icon name="plus" class="h-3.5 w-3.5" />
              New task
            </button>
          }
        />

        <div class="card bg-base-100 shadow-xs ring-1 ring-base-300">
          <div class="overflow-x-auto">
            <table class="table max-md:block md:[&_td]:py-5">
              <thead class="bg-base-200/60 max-md:sr-only">
                <tr class="text-xs font-semibold text-base-content/70">
                  <th>ID</th>
                  <th>Task</th>
                  <th>Event</th>
                  <th>Enabled</th>
                  <th class="text-right">Actions</th>
                </tr>
              </thead>
              <tbody class="max-md:block">
                {tasks.map((task) => (
                  <tr class="align-top hover:bg-primary/3 max-md:grid max-md:grid-cols-2 max-md:gap-3 max-md:p-4 max-md:[&_.btn]:min-h-10 max-md:[&>td]:min-w-0 max-md:[&>td]:p-0 max-md:[&>td]:wrap-anywhere max-md:[&>td:last-child]:col-span-2 max-md:[&>td:nth-child(2)]:col-span-2">
                    <td class="font-mono text-xs">
                      <MobileLabel label="ID" />#{task.id}
                    </td>
                    <td class="min-w-55">
                      <MobileLabel label="Task" />
                      <div class="font-medium wrap-anywhere">{task.name}</div>
                      <div class="mt-0.5 max-w-[320px] truncate text-xs text-base-content/65">
                        {task.description || ""}
                      </div>
                    </td>
                    <td>
                      <MobileLabel label="Event" />
                      <span class="badge gap-1 badge-soft badge-sm badge-secondary">
                        <Icon name="database" class="h-3 w-3" />
                        {task.event_type}
                      </span>
                      <div class="mt-1 font-mono text-xs text-base-content/70">
                        {task.table_name}
                      </div>
                    </td>
                    <td>
                      <MobileLabel label="Enabled" />
                      <input
                        aria-label={`Enable ${task.name}`}
                        type="checkbox"
                        class="toggle toggle-primary toggle-sm"
                        checked={task.enabled}
                        yukino-sentry-ev="conditions-toggle"
                        yukino-sentry-msg={task.name}
                        yukino-sentry-task-id={String(task.id)}
                        yukino-sentry-enabled={String(!task.enabled)}
                        onChange={() => this.toggle(task, !task.enabled)}
                      />
                    </td>
                    <td>
                      <div class="flex flex-wrap items-center justify-end gap-1">
                        <div class="flex items-center gap-1">
                          <input
                            class="input w-24 input-sm max-md:min-h-10"
                            placeholder="Record ID"
                            aria-label="Record ID"
                            inputMode="numeric"
                            value={this.testRecordId}
                            onInput={(e: Event) =>
                              (this.testRecordId = (
                                e.target as HTMLInputElement
                              ).value)
                            }
                          />
                          <button
                            type="button"
                            class="btn gap-1 rounded-lg btn-soft btn-accent btn-xs"
                            title="Run one audit against the given record (or the latest one)"
                            disabled={this.running.has(task.id)}
                            yukino-sentry-ev="conditions-test-run"
                            yukino-sentry-msg={task.name}
                            yukino-sentry-task-id={String(task.id)}
                            onClick={() => this.testRun(task)}
                          >
                            <Icon name="flask-conical" class="h-3 w-3" />
                            Test run
                          </button>
                        </div>
                        <button
                          type="button"
                          class="btn rounded-lg btn-ghost btn-xs"
                          yukino-sentry-ev="conditions-edit-open"
                          yukino-sentry-msg={task.name}
                          yukino-sentry-task-id={String(task.id)}
                          onClick={() =>
                            (this.form = {
                              id: task.id,
                              name: task.name,
                              description: task.description,
                              table_name: task.table_name,
                              prompt: task.prompt,
                              model: task.model,
                              enabled: task.enabled,
                            })
                          }
                        >
                          Edit
                        </button>
                        <button
                          type="button"
                          aria-label={`Delete ${task.name}`}
                          class="btn rounded-lg btn-ghost text-error btn-xs"
                          yukino-sentry-ev="conditions-delete"
                          yukino-sentry-msg={task.name}
                          yukino-sentry-task-id={String(task.id)}
                          onClick={() => this.removeTask(task)}
                        >
                          <Icon name="trash-2" class="h-3 w-3" />
                        </button>
                      </div>
                    </td>
                  </tr>
                ))}
                {tasks.length === 0 ? (
                  <tr>
                    <td
                      colspan={5}
                      class="py-10 text-center text-sm text-base-content/65"
                    >
                      <EmptyState icon="zap" title="No condition tasks yet" />
                    </td>
                  </tr>
                ) : null}
              </tbody>
            </table>
          </div>
        </div>

        {this.formModal()}
      </div>
    );
  }
}

declare global {
  interface HTMLElementTagNameMap {
    "conditions-page": ConditionsPage;
  }
}
