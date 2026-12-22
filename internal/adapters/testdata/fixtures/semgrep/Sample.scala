import java.io.IOException

class Sample {
  def emptyCatch(): Unit = {
    try {
      work()
    } catch {
      case e: IOException => // want: code/empty-catch
    }
  }

  def emptyCatchAsUnit(): Unit = {
    try {
      work()
    } catch {
      case e: IOException => () // want: code/empty-catch
    }
  }

  def emptyCatchOfAnything(): Unit = {
    try {
      work()
    } catch {
      case _: IOException => // want: code/empty-catch
    }
  }

  def emptyCatchBeforeFinally(): Unit = {
    try {
      work()
    } catch {
      case e: IOException => // want: code/empty-catch
    } finally {
      close()
    }
  }

  def handledCatch(): Unit = {
    try {
      work()
    } catch {
      case e: IOException => recover(e)
    }
  }

  def logAndSwallow(): Unit = {
    try {
      work()
    } catch {
      case e: IOException => logger.error("failed", e) // want: code/log-and-swallow
    }
  }

  def logAndRethrow(): Unit = {
    try {
      work()
    } catch {
      case e: IOException =>
        logger.error("failed", e)
        throw e
    }
  }

  def debugPrint(): Unit = {
    println("here") // want: code/debug-logging
    logger.info("started")
  }

  def redundantBoolean(ready: Boolean): Boolean = {
    if (ready == true) { // want: structure/redundant-boolean
      return work()
    }
    ready
  }

  def branchToBoolean(n: Int): Boolean = {
    if (n > 3) true else false // want: structure/if-else-returns-boolean
  }

  def branchToValue(n: Int): Boolean = {
    if (n > 3) work() else false
  }

  def pointlessRethrow(): Unit = {
    try {
      work()
    } catch {
      case e: IOException => throw e // want: code/pointless-rethrow
    }
  }

  def wrapAndRethrow(): Unit = {
    try {
      work()
    } catch {
      case e: IOException => throw new IllegalStateException(e)
    }
  }

  def broadCatch(): Unit = {
    try {
      work()
    } catch {
      case e: Exception => recover(e) // want: code/broad-except
    }
  }

  def sleepToSynchronise(): Unit = {
    Thread.sleep(500) // want: code/sleep-to-fix-race
  }
}

object Sample {
  private val instance = new Sample

  def getInstance(): Sample = { // want: structure/singleton
    instance
  }
}
