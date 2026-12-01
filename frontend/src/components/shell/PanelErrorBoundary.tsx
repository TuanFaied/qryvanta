import { AlertTriangle } from "lucide-react";
import { Component, type ErrorInfo, type ReactNode } from "react";
import { Button } from "@/components/ui/button";
import { cn } from "@/lib/utils";

interface PanelErrorBoundaryProps {
  /** What the user calls this part of the window, for example "Results panel". */
  name: string;
  children: ReactNode;
  /** "panel" fills the panel's space; "overlay" floats over the window (for dialogs). */
  variant?: "panel" | "overlay";
  className?: string;
}

interface State {
  error: Error | null;
}

/**
 * Keeps a rendering error in one panel from blanking the whole window. The panel shows what
 * failed and a button that renders it again; the details (component stack) go to the
 * developer console, never into the UI.
 */
export class PanelErrorBoundary extends Component<PanelErrorBoundaryProps, State> {
  override state: State = { error: null };

  static getDerivedStateFromError(error: unknown): State {
    return { error: error instanceof Error ? error : new Error(String(error)) };
  }

  override componentDidCatch(error: unknown, info: ErrorInfo) {
    console.error(`${this.props.name} stopped working`, error, info.componentStack);
  }

  private reset = () => this.setState({ error: null });

  override render() {
    const { error } = this.state;
    if (!error) return this.props.children;
    const { name, variant = "panel", className } = this.props;
    return (
      <div
        role="alert"
        className={cn(
          "flex flex-col items-start gap-2 p-4 text-xs",
          variant === "panel" ? "h-full w-full bg-panel" : "fixed right-4 bottom-10 z-50 max-w-sm rounded-md border bg-popover shadow-lg",
          className,
        )}
      >
        <p className="flex items-center gap-2 font-medium">
          <AlertTriangle className="size-4 shrink-0 text-destructive" />
          {name} stopped working
        </p>
        <p className="selectable text-muted-foreground">
          {firstLine(error.message) || "An unexpected error occurred."} The rest of Qryvanta is not affected.
        </p>
        <Button size="sm" variant="outline" className="h-7 text-xs" onClick={this.reset}>
          {variant === "panel" ? "Reload panel" : "Close"}
        </Button>
      </div>
    );
  }
}

/** The first line of an error message, ending in a period: stack-like text stays out of the UI. */
function firstLine(message: string): string {
  const line = message.split("\n")[0]?.trim() ?? "";
  return line && !/[.!?]$/.test(line) ? `${line}.` : line;
}
