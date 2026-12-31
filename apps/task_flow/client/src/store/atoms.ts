import { atom, createStore } from "jotai/vanilla";
import {
  api,
  type ConditionTask,
  type ExecutionPage,
  type Overview,
  type RiskRecord,
  type ScheduledTaskHint,
} from "@/api/client";

export const store = createStore();

export const overviewAtom = atom<Overview | null>(null);
export const scheduledTasksAtom = atom<ScheduledTaskHint[]>([]);
export const conditionTasksAtom = atom<ConditionTask[]>([]);
export const executionsAtom = atom<ExecutionPage>({
  items: [],
  total: 0,
  page: 1,
  page_size: 20,
});
export const recordsAtom = atom<{ items: RiskRecord[]; total: number }>({
  items: [],
  total: 0,
});

export interface ExecutionFilter {
  page: number;
  pageSize: number;
  taskType: string;
  status: string;
}

export const execFilterAtom = atom<ExecutionFilter>({
  page: 1,
  pageSize: 15,
  taskType: "",
  status: "",
});

export interface Toast {
  seq: number;
  kind: "success" | "error" | "info";
  text: string;
}

export const toastAtom = atom<Toast | null>(null);
let toastSeq = 0;

export function showToast(kind: Toast["kind"], text: string) {
  toastSeq += 1;
  store.set(toastAtom, { seq: toastSeq, kind, text });
}

export function apiErrorMessage(err: unknown): string {
  if (err instanceof Error) return err.message;
  return String(err);
}

// Each resource tracks its own latest request. Ignore stale errors too.
function latestRefresh<T>(load: () => Promise<T>, publish: (value: T) => void) {
  let version = 0;
  return async (): Promise<void> => {
    const current = ++version;
    try {
      const value = await load();
      if (current === version) publish(value);
    } catch (error) {
      if (current === version) throw error;
    }
  };
}

export const refreshOverview = latestRefresh(api.overview, (value) =>
  store.set(overviewAtom, value),
);
export const refreshScheduled = latestRefresh(api.listScheduled, (value) =>
  store.set(scheduledTasksAtom, value),
);
export const refreshCondition = latestRefresh(api.listCondition, (value) =>
  store.set(conditionTasksAtom, value),
);
export const refreshRecords = latestRefresh(
  () => api.listRecords(1, 50),
  (value) => store.set(recordsAtom, value),
);

export async function refreshExecutions(
  override?: Partial<ExecutionFilter>,
): Promise<void> {
  const filter = { ...store.get(execFilterAtom), ...override };
  store.set(execFilterAtom, filter);
  try {
    const page = await api.listExecutions({
      page: filter.page,
      page_size: filter.pageSize,
      task_type: filter.taskType,
      status: filter.status,
    });
    // Every request publishes a fresh filter object, even on refresh.
    if (store.get(execFilterAtom) === filter) store.set(executionsAtom, page);
  } catch (error) {
    if (store.get(execFilterAtom) === filter) throw error;
  }
}

export const busyAtom = atom(false);
