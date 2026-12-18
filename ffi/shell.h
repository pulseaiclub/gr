#ifndef GR_SHELL_H
#define GR_SHELL_H

#include <stddef.h>
#include <stdint.h>

typedef struct {
    char *ptr;
    size_t len;
} gr_buffer;

void *gr_shell_new(void);
int32_t gr_shell_cancel(void *handle, uint64_t run_id);
int32_t gr_shell_run(void *handle, uint64_t run_id, const char *command, size_t command_len,
                     const char *cwd, size_t cwd_len, const char *env_json,
                     size_t env_json_len, uint64_t timeout_ms, gr_buffer *out);
int32_t gr_shell_read(void *handle, gr_buffer *out);
void gr_shell_free(void *handle);
void gr_buffer_free(gr_buffer buffer);

#endif
