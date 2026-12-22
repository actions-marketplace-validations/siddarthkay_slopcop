#include <chrono>
#include <cstdio>
#include <iostream>
#include <stdexcept>
#include <thread>

void emptyCatch() {
  try { // want: code/empty-catch
    work();
  } catch (const std::runtime_error& e) {
  }
}

void emptyCatchAll() {
  try { // want: code/empty-catch
    work();
  } catch (...) {
  }
}

void handledCatch() {
  try {
    work();
  } catch (const std::runtime_error& e) {
    recover(e);
  }
}

void debugPrint(int value) {
  printf("DEBUG: value is %d\n", value); // want: code/debug-logging
  std::cerr << "[debug] value is " << value << std::endl; // want: code/debug-logging
  printf("usage: sample <path>\n");
  std::cout << "sample: done" << std::endl;
}

bool redundantBoolean(bool ready) {
  if (ready == true) { // want: structure/redundant-boolean
    return work();
  }
  return ready;
}

void sleepToSynchronise() {
  std::this_thread::sleep_for(std::chrono::milliseconds(500)); // want: code/sleep-to-fix-race
  usleep(500000); // want: code/sleep-to-fix-race
}
