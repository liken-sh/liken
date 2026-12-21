/* Makes the recorder's disk slow, through LD_PRELOAD: SLOW_WRITE_US and
 * SLOW_SYNC_US are the microseconds that each write and each sync take
 * longer. Docker can limit the speed of a real disk instead, but the
 * filesystem's journal then waits for the slow files, and every other
 * program on that disk waits with it. */
#define _GNU_SOURCE
#include <stdlib.h>
#include <sys/syscall.h>
#include <sys/types.h>
#include <unistd.h>

static void wait_for(const char *variable) {
  const char *microseconds = getenv(variable);
  if (microseconds != NULL) {
    usleep(atoi(microseconds));
  }
}

ssize_t pwrite64(int file, const void *bytes, size_t count, off64_t offset) {
  wait_for("SLOW_WRITE_US");
  return syscall(SYS_pwrite64, file, bytes, count, offset);
}

int fdatasync(int file) {
  wait_for("SLOW_SYNC_US");
  return syscall(SYS_fdatasync, file);
}
