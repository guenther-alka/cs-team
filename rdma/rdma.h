#include <stdint.h>
#include <rdma/rdma_cma.h>

typedef struct rd_conn {
	struct rdma_cm_id *id;
	struct ibv_pd *pd;
	struct ibv_comp_channel *ch;
	struct ibv_cq *cq;
	struct ibv_mr *rmr, *smr, **bmr; /* receive, send, RDMA read/write buffers */
	char *rbuf, *sbuf, **bbuf;
	int nrecv, rsize, nsend, ssize, nbuf, bsize;
	int rd_in, rd_out; /* responder resources, initiator depth */
} rd_conn;

typedef struct rd_event {
	int type;          /* 1 connect request, 2 disconnected, 0 other */
	rd_conn *conn;
} rd_event;

typedef struct rd_wc {
	uint64_t id;
	int status;
	uint32_t len;
} rd_wc;

int rd_load(void);
int rd_listen(const char *host, const char *port, struct rdma_event_channel **ch, struct rdma_cm_id **id);
void rd_unlisten(struct rdma_event_channel *ch, struct rdma_cm_id *id);
int rd_event_next(struct rdma_event_channel *ch, int timeout_ms, int nrecv, int rsize, int nsend, int ssize, int nbuf, int bsize, rd_event *out);
int rd_accept(rd_conn *c);
int rd_post_recv(rd_conn *c, int i);
int rd_post_send(rd_conn *c, int i, int len, uint32_t invalidate);
int rd_buffer(rd_conn *c, int i);
int rd_post_rdma(rd_conn *c, int i, int len, uint64_t addr, uint32_t rkey, int write);
int rd_post_rdma_at(rd_conn *c, int i, int off, int len, uint64_t addr, uint32_t rkey, int write);
int rd_poll(rd_conn *c, rd_wc *wc, int max, int timeout_ms);
void rd_disconnect(rd_conn *c);
void rd_free(rd_conn *c);
void rd_addr(rd_conn *c, int peer, char *ip, int iplen, int *port);
int rd_capable(const char *ip);

/* work request ids: kind << 56 | index */
#define RD_RECV 1ULL
#define RD_SEND 2ULL
#define RD_DATA 3ULL
