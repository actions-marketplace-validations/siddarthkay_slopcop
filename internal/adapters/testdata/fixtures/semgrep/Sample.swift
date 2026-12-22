import Foundation

final class Sample {
    private static let instance = Sample()

    func emptyCatch() {
        do { // want: code/empty-catch
            try work()
        } catch {
        }
    }

    func handledCatch() {
        do {
            try work()
        } catch {
            recover(error)
        }
    }

    func debugPrint(value: Int) {
        debugPrint(value) // want: code/debug-logging
        dump(value) // want: code/debug-logging
        print("DEBUG: value is \(value)") // want: code/debug-logging
        print("Usage: sample <path>")
        logger.info("started")
    }

    static func sharedInstance() -> Sample { // want: structure/singleton
        return instance
    }

    func sleepToSynchronise() {
        Thread.sleep(forTimeInterval: 0.5) // want: code/sleep-to-fix-race
        sleep(1) // want: code/sleep-to-fix-race
    }
}
