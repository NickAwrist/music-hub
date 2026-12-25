"""Guard the app's error boundary. Generated RPC clients and tests aren't app code."""
import re
import sys
from pathlib import Path

root = Path(__file__).parent / "MusicHub"
# Only these presentation sites may construct native alerts.
alerts = {
    ("Views/RootView.swift", ".alert(model.session == nil ?"),  # Confirm an incoming pairing link.
    ("Configuration/ConfigurationOptions.swift", ".alert(change == .remove ?"),  # Confirm a server change.
    ("DesignSystem/ListState.swift", "alert(title, isPresented: Binding("),  # Shared failureAlert.
    ("DesignSystem/ListState.swift", "alert(title, isPresented: isPresented)"),  # Playlist name input.
}
rules = {
    "discarded throw": r"\btry[?!](?!\s+await\s+Task\.sleep\()",  # Sleep throws only for cancellation.
    "empty catch": r"\bcatch[^{]*\{\s*\}",
    "direct output": r"\b(?:print|debugPrint|NSLog|os_log|fatalError)\s*\(",
    "direct error logging": r"(?i)\b(?:log\.add|logger\.error)\([^\n]*(?:\berror\b|failed|failure|\.localizedDescription)",
    "unhandled error text": r'\b(?:failure|problem|errorMessage|said)\s*=\s*"|\.localizedDescription\b',
    "alert": r"\.?\balert\s*\(",
}
bad = False
for path in sorted(root.rglob("*.swift")):
    name = path.relative_to(root).as_posix()
    if name.startswith("Generated/"):
        continue
    code = re.sub(r"(?m)^\s*//[^\n]*", lambda m: "\n" * m[0].count("\n"), path.read_text())
    for kind, pattern in rules.items():
        for match in re.finditer(pattern, code):
            if kind == "unhandled error text" and name == "Errors/HubError.swift":
                continue  # Typed reasons can supply a specific sentence to ErrorHandler.
            if kind == "alert":
                call = match[0] + code[match.end():].lstrip()
                if any(name == file and call.startswith(prefix) for file, prefix in alerts):
                    continue
            if kind == "direct error logging" and name == "Errors/ErrorHandler.swift":
                continue  # The central handler owns error logging.
            line = code.count("\n", 0, match.start()) + 1
            print(f"{name}:{line}: {kind} — use HubError and ErrorHandler", file=sys.stderr)
            bad = True
sys.exit(int(bad))
