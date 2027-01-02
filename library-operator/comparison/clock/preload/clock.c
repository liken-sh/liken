// The clock of a comparison for a program that uses the C library. LD_PRELOAD
// puts these functions in front of the library's own.
//
// The wall clock stands still at COMPARISON_CLOCK, in nanoseconds since 1970.
// Every monotonic clock runs COMPARISON_SPEED times faster, and every wait
// takes that much less of the real time. clock.go says what this is for.

#define _GNU_SOURCE
#include <dlfcn.h>
#include <errno.h>
#include <linux/futex.h>
#include <poll.h>
#include <pthread.h>
#include <stdarg.h>
#include <stdlib.h>
#include <sys/epoll.h>
#include <sys/select.h>
#include <sys/syscall.h>
#include <sys/time.h>
#include <time.h>
#include <unistd.h>

#define SECOND 1000000000LL

static long long wall, speed = 1;
static long (*real_syscall)(long, ...);

__attribute__((constructor)) static void read_variables(void) {
	const char *text = getenv("COMPARISON_CLOCK");
	if (text) wall = atoll(text);
	text = getenv("COMPARISON_SPEED");
	if (text && atoll(text) > 1) speed = atoll(text);
}

static long raw(long number, long a, long b, long c, long d, long e, long f) {
	if (!real_syscall) real_syscall = dlsym(RTLD_NEXT, "syscall");
	return real_syscall(number, a, b, c, d, e, f);
}

static long long nanos(const struct timespec *t) { return t->tv_sec * SECOND + t->tv_nsec; }

static struct timespec spec(long long n) {
	struct timespec t = {n / SECOND, n % SECOND};
	return t;
}

static int is_wall(clockid_t id) { return id == CLOCK_REALTIME || id == CLOCK_REALTIME_COARSE || id == CLOCK_TAI; }
static int is_elapsed(clockid_t id) {
	return id == CLOCK_MONOTONIC || id == CLOCK_MONOTONIC_COARSE || id == CLOCK_MONOTONIC_RAW || id == CLOCK_BOOTTIME;
}

static long long real_now(clockid_t id) {
	struct timespec t;
	raw(SYS_clock_gettime, id, (long)&t, 0, 0, 0, 0);
	return nanos(&t);
}

int clock_gettime(clockid_t id, struct timespec *t) {
	if (is_wall(id) && wall) {
		*t = spec(wall);
		return 0;
	}
	int answer = raw(SYS_clock_gettime, id, (long)t, 0, 0, 0, 0);
	if (answer == 0 && is_elapsed(id)) *t = spec(nanos(t) * speed);
	return answer;
}

int gettimeofday(struct timeval *restrict t, void *restrict zone) {
	(void)zone;
	struct timespec now;
	clock_gettime(CLOCK_REALTIME, &now);
	t->tv_sec = now.tv_sec;
	t->tv_usec = now.tv_nsec / 1000;
	return 0;
}

time_t time(time_t *to) {
	struct timespec now;
	clock_gettime(CLOCK_REALTIME, &now);
	if (to) *to = now.tv_sec;
	return now.tv_sec;
}

// A wait of some length, in the real time. A wait never becomes none.
static struct timespec shorter(const struct timespec *t) {
	long long n = nanos(t);
	return spec(n > 0 && n / speed == 0 ? 1 : n / speed);
}

// A moment of this clock as one of the real clock. The wall clock stands
// still, so what is left until a moment of it is a length.
static struct timespec moment(clockid_t id, const struct timespec *t) {
	if (is_wall(id) && wall) return spec(real_now(id) + (nanos(t) > wall ? (nanos(t) - wall) / speed : 0));
	return spec(nanos(t) / speed);
}

int nanosleep(const struct timespec *t, struct timespec *left) {
	struct timespec real = shorter(t);
	return raw(SYS_nanosleep, (long)&real, (long)left, 0, 0, 0, 0);
}

int clock_nanosleep(clockid_t id, int flags, const struct timespec *t, struct timespec *left) {
	struct timespec real = flags & TIMER_ABSTIME ? moment(id, t) : shorter(t);
	return raw(SYS_clock_nanosleep, id, flags, (long)&real, (long)left, 0, 0) == 0 ? 0 : errno;
}

int usleep(useconds_t t) {
	struct timespec length = spec(t * 1000LL);
	return nanosleep(&length, NULL);
}

unsigned int sleep(unsigned int t) {
	struct timespec length = spec(t * SECOND);
	nanosleep(&length, NULL);
	return 0;
}

static int millis(int t) { return t <= 0 ? t : (t + speed - 1) / speed; }

int poll(struct pollfd *files, nfds_t count, int timeout) { return raw(SYS_poll, (long)files, count, millis(timeout), 0, 0, 0); }

int ppoll(struct pollfd *files, nfds_t count, const struct timespec *t, const sigset_t *mask) {
	struct timespec real;
	if (t) real = shorter(t);
	return raw(SYS_ppoll, (long)files, count, (long)(t ? &real : NULL), (long)mask, 8, 0);
}

int epoll_pwait(int epoll, struct epoll_event *events, int count, int timeout, const sigset_t *mask) {
	return raw(SYS_epoll_pwait, epoll, (long)events, count, millis(timeout), (long)mask, 8);
}

int epoll_wait(int epoll, struct epoll_event *events, int count, int timeout) {
	return epoll_pwait(epoll, events, count, timeout, NULL);
}

int select(int count, fd_set *restrict in, fd_set *restrict out, fd_set *restrict failed, struct timeval *restrict t) {
	struct timespec real;
	if (t) {
		real = spec(t->tv_sec * SECOND + t->tv_usec * 1000LL);
		real = shorter(&real);
	}
	return raw(SYS_pselect6, count, (long)in, (long)out, (long)failed, (long)(t ? &real : NULL), 0);
}

int pthread_cond_clockwait(pthread_cond_t *c, pthread_mutex_t *m, clockid_t id, const struct timespec *t) {
	static int (*real)(pthread_cond_t *, pthread_mutex_t *, clockid_t, const struct timespec *);
	if (!real) real = dlsym(RTLD_NEXT, "pthread_cond_clockwait");
	struct timespec until = moment(id, t);
	return real(c, m, id, &until);
}

// The standard library of Rust waits on a futex with a call of its own. A
// plain wait has a length, and a wait with a set of bits has a moment.
long syscall(long number, ...) {
	va_list list;
	va_start(list, number);
	long a = va_arg(list, long), b = va_arg(list, long), c = va_arg(list, long);
	long d = va_arg(list, long), e = va_arg(list, long), f = va_arg(list, long);
	va_end(list);
	if (number == SYS_clock_gettime) return clock_gettime(a, (struct timespec *)b);
	struct timespec real;
	if (number == SYS_futex && d) {
		int operation = b & FUTEX_CMD_MASK;
		if (operation == FUTEX_WAIT) {
			real = shorter((const struct timespec *)d);
			d = (long)&real;
		} else if (operation == FUTEX_WAIT_BITSET) {
			real = moment(b & FUTEX_CLOCK_REALTIME ? CLOCK_REALTIME : CLOCK_MONOTONIC, (const struct timespec *)d);
			d = (long)&real;
		}
	}
	return raw(number, a, b, c, d, e, f);
}
