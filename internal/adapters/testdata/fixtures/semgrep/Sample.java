import java.io.IOException;

class Sample {
  private static final Sample instance = new Sample();

  void emptyCatch() {
    try {
      work();
    } catch (IOException e) { // want: code/empty-catch
    }
  }

  void emptyCatchBeforeFinally() {
    try {
      work();
    } catch (IOException | IllegalStateException e) { // want: code/empty-catch
    } finally {
      close();
    }
  }

  void emptyCatchWithResources() {
    try (Reader reader = open()) {
      work(reader);
    } catch (IOException e) { // want: code/empty-catch
    }
  }

  void handledCatch() {
    try {
      work();
    } catch (IOException e) {
      recover(e);
    }
  }

  void logAndSwallow() {
    try {
      work();
    } catch (IOException e) { // want: code/log-and-swallow
      logger.error("failed", e);
    }
  }

  void logAndRethrow() throws IOException {
    try {
      work();
    } catch (IOException e) {
      logger.error("failed", e);
      throw e;
    }
  }

  void debugPrint() {
    System.out.println("here"); // want: code/debug-logging
    System.err.println("here"); // want: code/debug-logging
    logger.info("started");
  }

  boolean redundantBoolean(boolean ready) {
    if (ready == true) { // want: structure/redundant-boolean
      return work();
    }
    return ready;
  }

  boolean branchToBoolean(int n) {
    if (n > 3) { // want: structure/if-else-returns-boolean
      return true;
    } else {
      return false;
    }
  }

  boolean branchToValue(int n) {
    if (n > 3) {
      return work();
    } else {
      return false;
    }
  }

  void pointlessRethrow() throws IOException {
    try {
      work();
    } catch (IOException e) { // want: code/pointless-rethrow
      throw e;
    }
  }

  void wrapAndRethrow() {
    try {
      work();
    } catch (IOException e) {
      throw new IllegalStateException(e);
    }
  }

  void broadCatch() {
    try {
      work();
    } catch (Exception e) { // want: code/broad-except
      recover(e);
    }
  }

  public static Sample getInstance() { // want: structure/singleton
    return instance;
  }

  void sleepToSynchronise() throws InterruptedException {
    Thread.sleep(500); // want: code/sleep-to-fix-race
  }
}
