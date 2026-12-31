import { customElement, LitElement, state } from "@yukino.js/lit-jsx";
import { atom, createStore } from "jotai/vanilla";
import { unsafeHTML } from "lit/directives/unsafe-html.js";
import cloud from "lucide-static/icons/cloud.svg";
import upload from "lucide-static/icons/cloud-upload.svg";
import download from "lucide-static/icons/download.svg";
import archive from "lucide-static/icons/file-archive.svg";
import fileIcon from "lucide-static/icons/file-text.svg";
import folder from "lucide-static/icons/folder-open.svg";
import search from "lucide-static/icons/search.svg";
import sun from "lucide-static/icons/sun.svg";
import moon from "lucide-static/icons/moon.svg";
import "./index.css";

if (SENTRY_DSN) {
  void import("@yukino.js/sentry").then(({ init }) =>
    init({ dsn: SENTRY_DSN, projectId: "cloud-storage-web" }),
  );
}

type Tier = "deep" | "low";
interface StoredFile {
  Name: string;
  URL: string;
  Type: Tier;
  Size: string;
  Time: string;
}
const files: StoredFile[] = JSON.parse(
  document.getElementById("files")!.textContent!,
);
const store = createStore();
const query = atom("");
const visibleFiles = atom((get) => {
  const term = get(query).trim().toLowerCase();
  return files.filter((file) => file.Name.toLowerCase().includes(term));
});

function icon(svg: string, classes = "size-5") {
  return (
    <span
      aria-hidden="true"
      class={`inline-flex shrink-0 [&>svg]:size-full ${classes}`}
    >
      {unsafeHTML(svg)}
    </span>
  );
}

@customElement("cloud-storage")
class CloudStorage extends LitElement {
  @state() private file?: File;
  @state() private tier: Tier = "deep";
  @state() private busy = false;
  @state() private error = "";
  @state() private dragging = false;
  private unsubscribe?: () => void;
  protected createRenderRoot() {
    return this;
  }
  connectedCallback() {
    super.connectedCallback();
    this.unsubscribe = store.sub(visibleFiles, () => this.requestUpdate());
  }
  disconnectedCallback() {
    this.unsubscribe?.();
    super.disconnectedCallback();
  }

  private select(files: FileList | null) {
    if (this.busy || !files?.length) return;
    this.file = files.length === 1 ? files[0] : undefined;
    this.error = this.file ? "" : "Choose one file at a time.";
  }
  private async send() {
    const file = this.file;
    if (!file || this.busy) return;
    this.busy = true;
    this.error = "";
    try {
      const response = await fetch("/upload", {
        method: "POST",
        headers: {
          StorageType: this.tier,
          FileName: btoa(
            String.fromCharCode(...new TextEncoder().encode(file.name)),
          ),
          "Content-Type": "application/octet-stream",
        },
        body: file,
      });
      if (response.ok) {
        location.reload();
        return;
      }
      this.error = "Upload failed (HTTP " + response.status + ").";
    } catch {
      this.error = "Upload failed. Check your connection and try again.";
    }
    this.busy = false;
  }

  private uploader() {
    return (
      <section class="card bg-base-100 border border-base-300 shadow-xs h-fit">
        <div class="card-body p-5 sm:p-6 gap-5">
          <h2 class="card-title">Upload file</h2>
          <label
            class={`flex flex-col items-center justify-center gap-3 text-center rounded-2xl border-2 border-dashed border-primary/35 cursor-pointer p-5 min-h-48 hover:bg-primary/10 focus-within:outline-2 focus-within:outline-primary ${this.dragging ? "bg-primary/15" : "bg-primary/4"}`}
            onDragOver={(event: DragEvent) => {
              event.preventDefault();
              this.dragging = true;
            }}
            onDragLeave={() => (this.dragging = false)}
            onDrop={(event: DragEvent) => {
              event.preventDefault();
              this.dragging = false;
              this.select(event.dataTransfer?.files ?? null);
            }}
          >
            <input
              type="file"
              aria-label="Select file"
              class="sr-only"
              disabled={this.busy}
              onChange={(event: Event) =>
                this.select((event.target as HTMLInputElement).files)
              }
            />
            {icon(
              this.file ? fileIcon : upload,
              "size-12 text-primary pointer-events-none",
            )}
            <span class="font-semibold wrap-anywhere max-w-full pointer-events-none">
              {this.file?.name ?? "Drop a file here"}
            </span>
            <span class="btn btn-soft btn-primary btn-sm pointer-events-none">
              {this.file ? "Change file" : "Choose file"}
            </span>
          </label>
          <fieldset class="fieldset gap-2" disabled={this.busy}>
            <legend class="fieldset-legend">Storage tier</legend>
            {(["deep", "low"] as const).map((tier) => (
              <label class="flex gap-3 cursor-pointer items-center rounded-xl border border-base-300 p-3 has-checked:bg-primary/5 has-checked:border-primary/50">
                {icon(
                  tier === "deep" ? archive : fileIcon,
                  "size-5 text-primary",
                )}
                <span class="text-sm font-semibold">
                  {tier === "deep" ? "Deep" : "Low"}
                </span>
                <span class="text-base-content/70">
                  {tier === "deep" ? "Compressed" : "Verbatim"}
                </span>
                <input
                  class="ml-auto radio radio-primary radio-sm"
                  type="radio"
                  name="storageType"
                  value={tier}
                  checked={this.tier === tier}
                  onChange={() => (this.tier = tier)}
                />
              </label>
            ))}
          </fieldset>
          <button
            class="btn btn-primary btn-soft min-h-11"
            disabled={this.busy || !this.file}
            onClick={() => this.send()}
          >
            {this.busy ? (
              <span class="loading loading-spinner" />
            ) : (
              icon(upload)
            )}
            {this.busy ? "Uploading..." : "Upload"}
          </button>
          {this.error ? (
            <div role="alert" class="alert alert-soft alert-error">
              {this.error}
            </div>
          ) : null}
        </div>
      </section>
    );
  }
  private library() {
    const results = store.get(visibleFiles);
    return (
      <section class="card min-w-0 h-fit bg-base-100 border border-base-300 shadow-xs">
        <div class="flex flex-wrap items-center justify-between gap-4 p-5 sm:p-6">
          <h2 class="card-title">
            Stored files{" "}
            <span class="badge badge-soft badge-primary">{results.length}</span>
          </h2>
          <label class="input w-full sm:w-56">
            {icon(search, "size-4 text-base-content/65")}
            <input
              type="search"
              aria-label="Search files"
              placeholder="Search files"
              onInput={(event: Event) =>
                store.set(query, (event.target as HTMLInputElement).value)
              }
            />
          </label>
        </div>
        <ul class="list">
          {results.map((file) => (
            <li class="flex gap-3 items-center px-4 sm:px-6 py-4 border-t border-base-300 hover:bg-base-200/60">
              <span class="hidden sm:grid size-11 shrink-0 place-items-center rounded-xl bg-primary/10 text-primary">
                {icon(file.Type === "deep" ? archive : fileIcon)}
              </span>
              <div class="flex-1 min-w-0">
                <div class="font-semibold text-sm wrap-anywhere">
                  {file.Name}
                </div>
                <div class="mt-2 flex flex-wrap items-center gap-2 text-xs text-base-content/70">
                  <span
                    class={`badge badge-soft badge-sm ${file.Type === "deep" ? "badge-primary" : "badge-info"}`}
                  >
                    {file.Type === "deep" ? "Deep" : "Low"}
                  </span>
                  {file.Size}
                  <time>{file.Time}</time>
                </div>
              </div>
              <a
                class="btn btn-ghost btn-circle text-primary"
                aria-label={`Download ${file.Name}`}
                title="Download"
                href={file.URL}
                download
              >
                {icon(download)}
              </a>
            </li>
          ))}
        </ul>
        {!results.length ? (
          <div class="flex flex-col items-center gap-4 py-16 border-t border-base-300 text-base-content/65">
            {icon(folder, "size-14 text-primary/65")}
            <span>
              {files.length ? "No matching files" : "No files uploaded yet."}
            </span>
          </div>
        ) : null}
      </section>
    );
  }
  render() {
    return (
      <div class="min-h-dvh bg-base-200">
        <header class="border-b border-base-300 bg-base-100">
          <div class="navbar mx-auto max-w-6xl px-4 sm:px-8 py-4 gap-3">
            <span class="grid size-10 place-items-center bg-primary/10 text-primary rounded-xl">
              {icon(cloud, "size-6")}
            </span>
            <h1 class="font-bold tracking-tight sm:text-xl">
              Yukino Cloud Storage
            </h1>
            <button
              aria-label="Toggle color theme"
              class="ml-auto btn btn-ghost btn-circle"
              onClick={() => {
                const root = document.documentElement;
                const theme = root.dataset.theme === "dark" ? "light" : "dark";
                root.dataset.theme = theme;
                try {
                  localStorage.setItem("cloud-storage-theme", theme);
                } catch {}
              }}
            >
              {icon(sun, "size-5 [[data-theme=light]_&]:hidden")}
              {icon(moon, "size-5 [[data-theme=dark]_&]:hidden")}
            </button>
          </div>
        </header>
        <main class="mx-auto grid max-w-6xl grid-cols-1 lg:grid-cols-[22rem_1fr] gap-6 px-4 sm:px-8 py-6 sm:py-10">
          {this.uploader()}
          {this.library()}
        </main>
      </div>
    );
  }
}
export { CloudStorage };
