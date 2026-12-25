import SwiftUI

struct ListState<Empty: View>: View {
    let isLoaded: Bool
    let isEmpty: Bool
    let problem: String?
    let retry: () async -> Void
    @ViewBuilder let empty: Empty

    var body: some View {
        if isLoaded {
            if isEmpty { empty }
        } else if let problem {
            ContentUnavailableView {
                Label("Not loaded", systemImage: "wifi.exclamationmark")
            } description: {
                Text(problem)
            } actions: {
                Button("Try Again") { Task { await retry() } }
            }
        } else {
            ProgressView().accessibilityLabel("Loading")
        }
    }
}

struct StaleNotice: View {
    let problem: String?

    var body: some View {
        if let problem {
            Label("Not up to date. \(problem)", systemImage: "wifi.exclamationmark")
                .font(.footnote)
                .foregroundStyle(.secondary)
                .listRowSeparator(.hidden)
        }
    }
}

extension View {
    func failureAlert(_ title: LocalizedStringKey, _ failure: Binding<String?>) -> some View {
        failureAlert(Text(title), failure)
    }

    func failureAlert(_ title: Text, _ failure: Binding<String?>) -> some View {
        alert(
            title, isPresented: Binding(get: { failure.wrappedValue != nil }, set: { if !$0 { failure.wrappedValue = nil } }),
            presenting: failure.wrappedValue
        ) { _ in
            Button("OK") {}
        } message: {
            Text($0)
        }
    }

    func nameAlert(
        _ title: LocalizedStringKey, isPresented: Binding<Bool>, name: Binding<String>,
        confirm: LocalizedStringKey, onConfirm: @escaping (String) -> Void
    ) -> some View {
        alert(title, isPresented: isPresented) {
            TextField("Name", text: name)
            Button(confirm) { onConfirm(name.wrappedValue) }
                .disabled(name.wrappedValue.trimmingCharacters(in: .whitespaces).isEmpty)
            Button("Cancel", role: .cancel) {}
        }
    }
}
