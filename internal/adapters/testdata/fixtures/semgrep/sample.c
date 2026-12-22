#include <stdbool.h>
#include <stdio.h>
#include <unistd.h>

void debug_print(int value) {
  printf("DEBUG: value is %d\n", value); // want: code/debug-logging
  fprintf(stderr, "dbg: here\n"); // want: code/debug-logging
  printf("usage: sample <path>\n");
  fprintf(stderr, "sample: cannot open %s\n", "path");
}

bool redundant_boolean(bool ready) {
  if (ready == true) { // want: structure/redundant-boolean
    return work();
  }
  return ready;
}

void sleep_to_synchronise(void) {
  sleep(1); // want: code/sleep-to-fix-race
  usleep(500000); // want: code/sleep-to-fix-race
}
