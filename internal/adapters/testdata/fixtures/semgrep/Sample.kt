import java.io.IOException

class Sample {
    fun emptyCatch() {
        try {
            work()
        } catch (e: IOException) { // want: code/empty-catch
        }
    }

    fun emptyCatchBeforeFinally() {
        try {
            work()
        } catch (e: IOException) { // want: code/empty-catch
        } finally {
            close()
        }
    }

    fun handledCatch() {
        try {
            work()
        } catch (e: IOException) {
            recover(e)
        }
    }

    fun logAndSwallow() {
        try {
            work()
        } catch (e: IOException) { // want: code/log-and-swallow
            logger.error("failed", e)
        }
    }

    fun logAndRethrow() {
        try {
            work()
        } catch (e: IOException) {
            logger.error("failed", e)
            throw e
        }
    }

    fun debugPrint() {
        println("here") // want: code/debug-logging
        logger.info("started")
    }

    fun redundantBoolean(ready: Boolean): Boolean {
        if (ready == true) { // want: structure/redundant-boolean
            return work()
        }
        return ready
    }

    fun branchToBoolean(n: Int): Boolean {
        if (n > 3) { // want: structure/if-else-returns-boolean
            return true
        } else {
            return false
        }
    }

    fun branchToValue(n: Int): Boolean {
        if (n > 3) {
            return work()
        } else {
            return false
        }
    }

    fun pointlessRethrow() {
        try {
            work()
        } catch (e: IOException) { // want: code/pointless-rethrow
            throw e
        }
    }

    fun wrapAndRethrow() {
        try {
            work()
        } catch (e: IOException) {
            throw IllegalStateException(e)
        }
    }

    fun broadCatch() {
        try {
            work()
        } catch (e: Exception) { // want: code/broad-except
            recover(e)
        }
    }

    fun sleepToSynchronise() {
        Thread.sleep(500) // want: code/sleep-to-fix-race
    }

    companion object {
        private val instance = Sample()

        fun getInstance(): Sample { // want: structure/singleton
            return instance
        }
    }
}
