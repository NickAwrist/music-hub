/// Exponential backoff doubling from `first` (default 500 ms) up to `longest` (default 15 s).
struct Backoff {
    var first = Duration.milliseconds(500)
    var longest = Duration.seconds(15)
    private var upcoming: Duration?

    init(first: Duration = .milliseconds(500), longest: Duration = .seconds(15)) {
        self.first = first
        self.longest = longest
    }

    mutating func next() -> Duration {
        let delay = upcoming ?? first
        upcoming = min(delay * 2, longest)
        return delay
    }

    mutating func reset() { upcoming = nil }
}
