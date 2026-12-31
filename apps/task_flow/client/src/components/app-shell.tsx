import { customElement, state } from "@yukino.js/lit-jsx";
import {
  createBrowserRouter,
  Link,
  NavLink,
  router,
  RoutedElement,
  type RouteConfig,
  type RouteProps,
} from "@yukino.js/lit-jsx/community";
import { keyed } from "lit/directives/keyed.js";
import { store, toastAtom } from "@/store/atoms";
import { Icon, type IconName } from "@/components/icon";
import { api } from "@/api/client";
import "@/pages/dashboard";
import "@/pages/scheduled";
import "@/pages/conditions";
import "@/pages/executions";
import "@/pages/execution-detail";
import "@/pages/records";
import "@/pages/monitor";

interface NavItem {
  path: string;
  label: string;
  icon: IconName;
  element: RouteConfig["element"];
}

const navItems: NavItem[] = [
  {
    path: "/",
    label: "Dashboard",
    icon: "layout-dashboard",
    element: () => <dashboard-page />,
  },
  {
    path: "/scheduled",
    label: "Scheduled tasks",
    icon: "calendar-clock",
    element: () => <scheduled-page />,
  },
  {
    path: "/conditions",
    label: "Condition tasks",
    icon: "zap",
    element: () => <conditions-page />,
  },
  {
    path: "/executions",
    label: "Executions",
    icon: "history",
    element: () => <executions-page />,
  },
  {
    path: "/records",
    label: "Risk records",
    icon: "database",
    element: () => <records-page />,
  },
  {
    path: "/monitor",
    label: "Cluster monitor",
    icon: "activity",
    element: () => <monitor-page />,
  },
];

function NotFound() {
  return (
    <div class="flex flex-col items-center gap-3 py-24 text-base-content/65">
      <Icon name="alert-triangle" class="h-10 w-10" />
      <div>Page not found</div>
      <Link
        to="/"
        className="btn min-h-10 rounded-lg btn-soft btn-primary btn-sm"
      >
        Back to dashboard
      </Link>
    </div>
  );
}

const routes: RouteConfig[] = [
  ...navItems,
  {
    path: "/executions/:id",
    element: ({ params }: RouteProps) => {
      const id = Number(params.id);
      if (!/^\d+$/.test(params.id) || !Number.isSafeInteger(id) || id < 1) {
        return <NotFound />;
      }
      // Each detail page loads its execution when connected.
      return keyed(id, <execution-detail-page executionId={id} />);
    },
  },
  { path: "*", element: NotFound },
];

@customElement("app-shell")
export class AppShell extends RoutedElement {
  @state() private toast = store.get(toastAtom);
  @state() private authenticationRequired = false;
  @state() private token = "";
  @state() private authError = "";
  @state() private authenticating = false;
  private onAuthRequired = () => {
    this.authenticationRequired = true;
  };

  private toastTimer: number | undefined;
  private unsubToast: (() => void) | undefined;

  connectedCallback(): void {
    super.connectedCallback();
    createBrowserRouter(routes);
    this.unsubToast = store.sub(toastAtom, () => {
      this.toast = store.get(toastAtom);
      window.clearTimeout(this.toastTimer);
      this.toastTimer = window.setTimeout(() => {
        this.toast = null;
      }, 3200);
    });
    window.addEventListener("task-flow-auth-required", this.onAuthRequired);
  }

  disconnectedCallback(): void {
    super.disconnectedCallback();
    router.stop();
    this.unsubToast?.();
    window.removeEventListener("task-flow-auth-required", this.onAuthRequired);
    window.clearTimeout(this.toastTimer);
  }

  private navLink(item: NavItem) {
    return (
      <NavLink
        aria-label={item.label}
        to={item.path}
        yukino-sentry-view="app-nav"
        yukino-sentry-ev={`nav${item.path === "/" ? "-dashboard" : item.path.replace(/\//g, "-")}`}
        yukino-sentry-msg={item.label}
        className={({ isActive }) =>
          `group flex min-h-11 min-w-11 items-center justify-center gap-3 rounded-xl px-3 py-2.5 text-sm font-medium transition-colors lg:justify-start ${
            isActive
              ? "bg-primary/10 font-semibold text-primary"
              : "text-base-content/70 hover:bg-base-200 hover:text-base-content"
          }`
        }
      >
        <Icon name={item.icon} class="h-4.5 w-4.5" />
        <span class="hidden whitespace-nowrap lg:inline">{item.label}</span>
      </NavLink>
    );
  }

  private toastNode() {
    if (!this.toast) return null;
    const palette = {
      success: "alert-success",
      error: "alert-error",
      info: "alert-info",
    }[this.toast.kind];
    const icon: IconName =
      this.toast.kind === "success"
        ? "check-circle"
        : this.toast.kind === "error"
          ? "x-circle"
          : "activity";
    return (
      <div
        role="status"
        aria-live="polite"
        class="pointer-events-none fixed bottom-6 left-1/2 z-50 max-w-[calc(100vw-2rem)] -translate-x-1/2"
      >
        <div class={`alert alert-soft shadow-lg ${palette}`}>
          <Icon name={icon} class="h-4 w-4" />
          <span class="text-sm wrap-anywhere">{this.toast.text}</span>
        </div>
      </div>
    );
  }

  render() {
    return (
      <div class="flex min-h-dvh flex-col bg-base-200 lg:flex-row">
        <a
          href="#main-content"
          class="sr-only focus:not-sr-only focus:fixed focus:top-4 focus:left-4 focus:z-50 focus:rounded-lg focus:bg-base-100 focus:p-3"
        >
          Skip to content
        </a>
        <aside class="sticky top-0 z-20 flex w-full shrink-0 flex-col border-b border-base-300 bg-base-100 px-3 py-2 lg:h-dvh lg:w-60 lg:border-r lg:border-b-0 lg:p-5">
          <div class="flex items-center justify-between lg:mb-9">
            <Link to="/" className="flex items-center gap-2.5 lg:px-2">
              <span class="grid size-10 place-items-center rounded-xl bg-primary/15 text-primary">
                <Icon name="workflow" class="size-6" />
              </span>
              <span class="flex flex-col leading-tight">
                <span class="text-xl font-bold tracking-tight">TaskFlow</span>
              </span>
            </Link>
            <button
              type="button"
              aria-label="Toggle color theme"
              title="Toggle color theme"
              class="btn btn-circle btn-ghost text-base-content/70"
              onClick={() => {
                const root = document.documentElement;
                const theme = root.dataset.theme === "dark" ? "light" : "dark";
                root.dataset.theme = theme;
                try {
                  localStorage.setItem("task-flow-theme", theme);
                } catch {}
              }}
            >
              <Icon name="moon" class="size-5 [[data-theme=dark]_&]:hidden" />
              <Icon name="sun" class="size-5 [[data-theme=light]_&]:hidden" />
            </button>
          </div>
          <nav
            aria-label="Main navigation"
            class="mt-1 grid grid-cols-6 gap-1 lg:flex lg:flex-col lg:gap-1.5 lg:[&>a:nth-child(4)]:mt-5"
          >
            {navItems.map((item) => this.navLink(item))}
          </nav>
        </aside>

        <main
          id="main-content"
          class="min-w-0 flex-1 px-4 py-6 sm:px-8 lg:px-9 lg:py-10"
        >
          <div class="mx-auto max-w-6xl max-sm:[&_input]:text-base max-sm:[&_select]:text-base max-sm:[&_textarea]:text-base">
            {router.render()}
          </div>
        </main>

        {this.toastNode()}
        {this.authenticationRequired ? (
          <div class="modal modal-open z-50 bg-base-200/70 p-4 backdrop-blur-sm">
            <form
              class="modal-box max-h-[calc(100dvh-2rem)] w-full max-w-sm overflow-y-auto rounded-xl bg-base-100 p-6 shadow-xl"
              role="dialog"
              aria-modal="true"
              aria-labelledby="auth-title"
              onSubmit={async (event: SubmitEvent) => {
                event.preventDefault();
                if (this.authenticating) return;
                this.authenticating = true;
                this.authError = "";
                sessionStorage.setItem("task-flow-token", this.token.trim());
                try {
                  await api.overview();
                  location.reload();
                } catch {
                  this.authError = "Invalid access token";
                  sessionStorage.removeItem("task-flow-token");
                } finally {
                  this.authenticating = false;
                }
              }}
            >
              <h2 id="auth-title" class="mb-5 text-xl font-semibold">
                Connect to TaskFlow
              </h2>
              <label class="mb-2 block text-sm" htmlFor="access-token">
                Access token
              </label>
              <input
                id="access-token"
                type="password"
                class="input mb-4 w-full"
                required
                autocomplete="current-password"
                value={this.token}
                onInput={(event: Event) => {
                  this.token = (event.target as HTMLInputElement).value;
                }}
              />
              {this.authError ? (
                <p role="alert" class="mb-3 text-sm text-error">
                  {this.authError}
                </p>
              ) : null}
              <button
                class="btn w-full rounded-lg btn-soft btn-primary"
                disabled={this.authenticating}
                type="submit"
              >
                Connect
              </button>
            </form>
          </div>
        ) : null}
      </div>
    );
  }
}

declare global {
  interface HTMLElementTagNameMap {
    "app-shell": AppShell;
  }
}
