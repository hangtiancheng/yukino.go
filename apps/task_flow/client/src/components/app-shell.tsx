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
    <div class="flex flex-col items-center gap-3 py-24 text-base-content/50">
      <Icon name="alert-triangle" class="h-10 w-10" />
      <div>Page not found</div>
      <Link to="/" className="btn rounded-full btn-primary btn-sm">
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
          `group flex min-h-11 min-w-11 items-center justify-center gap-3 rounded-xl px-3 py-2.5 text-sm font-medium transition-colors sm:justify-start ${
            isActive
              ? "bg-base-300/70 text-base-content"
              : "text-base-content/70 hover:bg-base-200 hover:text-base-content"
          }`
        }
      >
        <Icon name={item.icon} class="h-4.5 w-4.5" />
        <span class="hidden whitespace-nowrap sm:inline">{item.label}</span>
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
        <div class={`alert shadow-lg ${palette}`}>
          <Icon name={icon} class="h-4 w-4" />
          <span class="text-sm wrap-anywhere">{this.toast.text}</span>
        </div>
      </div>
    );
  }

  render() {
    return (
      <div class="flex min-h-dvh flex-col bg-base-100 lg:flex-row">
        <a
          href="#main-content"
          class="sr-only focus:not-sr-only focus:fixed focus:top-4 focus:left-4 focus:z-50 focus:rounded-lg focus:bg-base-100 focus:p-3"
        >
          Skip to content
        </a>
        <aside class="sticky top-0 z-20 flex w-full shrink-0 flex-col border-b border-base-300/50 bg-base-200 px-3 py-3 lg:h-screen lg:w-64 lg:border-r lg:border-b-0 lg:py-7">
          <Link to="/" className="mb-3 flex items-center gap-3 px-3 lg:mb-8">
            <span class="flex h-9 w-9 items-center justify-center rounded-lg border border-base-300 bg-base-100 text-base-content">
              <Icon name="zap" class="h-5 w-5" />
            </span>
            <span class="flex flex-col leading-tight">
              <span class="text-lg font-semibold tracking-tight">TaskFlow</span>
            </span>
          </Link>

          <nav
            aria-label="Main navigation"
            class="flex flex-1 flex-row justify-between gap-1 overflow-x-auto sm:justify-start lg:flex-col"
          >
            {navItems.map((item) => this.navLink(item))}
          </nav>
        </aside>

        <main
          id="main-content"
          class="min-w-0 flex-1 px-4 py-6 sm:px-8 lg:px-12 lg:py-12"
        >
          <div class="mx-auto max-w-6xl max-sm:[&_input]:text-base max-sm:[&_select]:text-base max-sm:[&_textarea]:text-base">
            {router.render()}
          </div>
        </main>

        {this.toastNode()}
        {this.authenticationRequired ? (
          <div class="fixed inset-0 z-50 flex items-center justify-center bg-base-content/20 p-4 backdrop-blur-sm">
            <form
              class="max-h-[calc(100dvh-2rem)] w-full max-w-sm overflow-y-auto rounded-xl bg-base-100 p-6 shadow-xl"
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
                class="btn w-full rounded-full btn-primary"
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
