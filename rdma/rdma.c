//go:build linux && cgo

#include <arpa/inet.h>
#include <errno.h>
#include <netdb.h>
#include <poll.h>
#include <stdlib.h>
#include <string.h>
#include <dlfcn.h>
#include <pthread.h>
#include "rdma.h"

/* librdmacm und libibverbs werden erst bei Bedarf geladen (rd_load, nur mit direct=on): das Binary startet auch
   auf Rechnern ohne diese Bibliotheken. Die Header liefern nur Typen und Inline-Funktionen (ibv_post_send/recv,
   ibv_poll_cq, ibv_req_notify_cq, rdma_get_*_addr); alle anderen Aufrufe laufen ueber die Zeiger p_<name>. */
#undef ibv_reg_mr /* Makro aus verbs.h: bindet sonst feste Symbole */

#define FN(ret, name, args) static ret (*p_##name) args;
FN(struct rdma_event_channel *, rdma_create_event_channel, (void))
FN(void, rdma_destroy_event_channel, (struct rdma_event_channel *))
FN(int, rdma_create_id, (struct rdma_event_channel *, struct rdma_cm_id **, void *, enum rdma_port_space))
FN(int, rdma_destroy_id, (struct rdma_cm_id *))
FN(int, rdma_bind_addr, (struct rdma_cm_id *, struct sockaddr *))
FN(int, rdma_listen, (struct rdma_cm_id *, int))
FN(int, rdma_create_qp, (struct rdma_cm_id *, struct ibv_pd *, struct ibv_qp_init_attr *))
FN(void, rdma_destroy_qp, (struct rdma_cm_id *))
FN(int, rdma_get_cm_event, (struct rdma_event_channel *, struct rdma_cm_event **))
FN(int, rdma_ack_cm_event, (struct rdma_cm_event *))
FN(int, rdma_reject, (struct rdma_cm_id *, const void *, uint8_t))
FN(int, rdma_accept, (struct rdma_cm_id *, struct rdma_conn_param *))
FN(int, rdma_disconnect, (struct rdma_cm_id *))
FN(struct ibv_pd *, ibv_alloc_pd, (struct ibv_context *))
FN(int, ibv_dealloc_pd, (struct ibv_pd *))
FN(struct ibv_comp_channel *, ibv_create_comp_channel, (struct ibv_context *))
FN(int, ibv_destroy_comp_channel, (struct ibv_comp_channel *))
FN(struct ibv_cq *, ibv_create_cq, (struct ibv_context *, int, void *, struct ibv_comp_channel *, int))
FN(int, ibv_destroy_cq, (struct ibv_cq *))
FN(struct ibv_mr *, ibv_reg_mr, (struct ibv_pd *, void *, size_t, int))
FN(int, ibv_dereg_mr, (struct ibv_mr *))
FN(int, ibv_query_device, (struct ibv_context *, struct ibv_device_attr *))
FN(int, ibv_get_cq_event, (struct ibv_comp_channel *, struct ibv_cq **, void **))
FN(void, ibv_ack_cq_events, (struct ibv_cq *, unsigned int))

#define rdma_create_event_channel p_rdma_create_event_channel
#define rdma_destroy_event_channel p_rdma_destroy_event_channel
#define rdma_create_id p_rdma_create_id
#define rdma_destroy_id p_rdma_destroy_id
#define rdma_bind_addr p_rdma_bind_addr
#define rdma_listen p_rdma_listen
#define rdma_create_qp p_rdma_create_qp
#define rdma_destroy_qp p_rdma_destroy_qp
#define rdma_get_cm_event p_rdma_get_cm_event
#define rdma_ack_cm_event p_rdma_ack_cm_event
#define rdma_reject p_rdma_reject
#define rdma_accept p_rdma_accept
#define rdma_disconnect p_rdma_disconnect
#define ibv_alloc_pd p_ibv_alloc_pd
#define ibv_dealloc_pd p_ibv_dealloc_pd
#define ibv_create_comp_channel p_ibv_create_comp_channel
#define ibv_destroy_comp_channel p_ibv_destroy_comp_channel
#define ibv_create_cq p_ibv_create_cq
#define ibv_destroy_cq p_ibv_destroy_cq
#define ibv_reg_mr p_ibv_reg_mr
#define ibv_dereg_mr p_ibv_dereg_mr
#define ibv_query_device p_ibv_query_device
#define ibv_get_cq_event p_ibv_get_cq_event
#define ibv_ack_cq_events p_ibv_ack_cq_events

static pthread_once_t load_once = PTHREAD_ONCE_INIT;
static int loaded; /* 1 = alle Funktionen da, -1 = Bibliothek oder Symbol fehlt */

static void load_all(void)
{
	void *cm = dlopen("librdmacm.so.1", RTLD_NOW | RTLD_GLOBAL);
	void *ib = dlopen("libibverbs.so.1", RTLD_NOW | RTLD_GLOBAL);
	int bad = 0;
	if (!cm || !ib) {
		loaded = -1;
		return;
	}
#define L(h, n) do { *(void **)&p_##n = dlsym(h, #n); if (!p_##n) bad = 1; } while (0)
	L(cm, rdma_create_event_channel); L(cm, rdma_destroy_event_channel); L(cm, rdma_create_id);
	L(cm, rdma_destroy_id); L(cm, rdma_bind_addr); L(cm, rdma_listen); L(cm, rdma_create_qp);
	L(cm, rdma_destroy_qp); L(cm, rdma_get_cm_event); L(cm, rdma_ack_cm_event); L(cm, rdma_reject);
	L(cm, rdma_accept); L(cm, rdma_disconnect);
	L(ib, ibv_alloc_pd); L(ib, ibv_dealloc_pd); L(ib, ibv_create_comp_channel); L(ib, ibv_destroy_comp_channel);
	L(ib, ibv_create_cq); L(ib, ibv_destroy_cq); L(ib, ibv_reg_mr); L(ib, ibv_dereg_mr);
	L(ib, ibv_query_device); L(ib, ibv_get_cq_event); L(ib, ibv_ack_cq_events);
#undef L
	loaded = bad ? -1 : 1;
}

/* rd_load: 0 = RDMA-Bibliotheken geladen, sonst -ENOENT (Bibliothek oder Funktion nicht vorhanden) */
int rd_load(void)
{
	pthread_once(&load_once, load_all);
	return loaded == 1 ? 0 : -ENOENT;
}

static int err(void) { return errno ? -errno : -1; }

int rd_listen(const char *host, const char *port, struct rdma_event_channel **ch, struct rdma_cm_id **id)
{
	struct addrinfo hint = { .ai_flags = AI_PASSIVE, .ai_family = AF_INET, .ai_socktype = SOCK_STREAM }, *ai;
	if (getaddrinfo(*host ? host : NULL, port, &hint, &ai))
		return -EINVAL;
	int rc = rd_load();
	if (rc) {
		freeaddrinfo(ai);
		return rc;
	}
	*ch = rdma_create_event_channel();
	if (!*ch || rdma_create_id(*ch, id, NULL, RDMA_PS_TCP) || rdma_bind_addr(*id, ai->ai_addr) || rdma_listen(*id, 16))
		rc = err();
	freeaddrinfo(ai);
	return rc;
}

void rd_unlisten(struct rdma_event_channel *ch, struct rdma_cm_id *id)
{
	rdma_destroy_id(id);
	rdma_destroy_event_channel(ch);
}

int rd_post_recv(rd_conn *c, int i)
{
	struct ibv_sge sge = { (uintptr_t)(c->rbuf + (size_t)i * c->rsize), c->rsize, c->rmr->lkey };
	struct ibv_recv_wr wr = { .wr_id = RD_RECV << 56 | i, .sg_list = &sge, .num_sge = 1 }, *bad;
	return -ibv_post_recv(c->id->qp, &wr, &bad);
}

/* invalidate != 0: the peer's memory registration ends with this message */
int rd_post_send(rd_conn *c, int i, int len, uint32_t invalidate)
{
	struct ibv_sge sge = { (uintptr_t)(c->sbuf + (size_t)i * c->ssize), len, c->smr->lkey };
	struct ibv_send_wr wr = { .wr_id = RD_SEND << 56 | i, .sg_list = &sge, .num_sge = 1,
				  .opcode = IBV_WR_SEND, .send_flags = IBV_SEND_SIGNALED }, *bad;
	if (invalidate) {
		wr.opcode = IBV_WR_SEND_WITH_INV;
		wr.invalidate_rkey = invalidate;
		wr.wr.rdma.rkey = invalidate; /* libsiw takes the STag from here */
	}
	return -ibv_post_send(c->id->qp, &wr, &bad);
}

/* rd_buffer: registered buffer i for RDMA read/write, created on first use.
   iWARP places read data with a tagged write, so the sink needs REMOTE_WRITE. */
int rd_buffer(rd_conn *c, int i)
{
	if (c->bmr[i])
		return 0;
	if (!c->bbuf[i] && !(c->bbuf[i] = malloc(c->bsize)))
		return -ENOMEM;
	c->bmr[i] = ibv_reg_mr(c->pd, c->bbuf[i], c->bsize, IBV_ACCESS_LOCAL_WRITE | IBV_ACCESS_REMOTE_WRITE);
	return c->bmr[i] ? 0 : err();
}

int rd_post_rdma_at(rd_conn *c, int i, int off, int len, uint64_t addr, uint32_t rkey, int write)
{
	struct ibv_sge sge = { (uintptr_t)c->bbuf[i] + off, len, c->bmr[i]->lkey };
	struct ibv_send_wr wr = { .wr_id = RD_DATA << 56 | i, .sg_list = &sge, .num_sge = 1,
				  .opcode = write ? IBV_WR_RDMA_WRITE : IBV_WR_RDMA_READ, .send_flags = IBV_SEND_SIGNALED }, *bad;
	wr.wr.rdma.remote_addr = addr;
	wr.wr.rdma.rkey = rkey;
	return -ibv_post_send(c->id->qp, &wr, &bad);
}

int rd_post_rdma(rd_conn *c, int i, int len, uint64_t addr, uint32_t rkey, int write)
{
	struct ibv_sge sge = { (uintptr_t)c->bbuf[i], len, c->bmr[i]->lkey };
	struct ibv_send_wr wr = { .wr_id = RD_DATA << 56 | i, .sg_list = &sge, .num_sge = 1,
				  .opcode = write ? IBV_WR_RDMA_WRITE : IBV_WR_RDMA_READ, .send_flags = IBV_SEND_SIGNALED }, *bad;
	wr.wr.rdma.remote_addr = addr;
	wr.wr.rdma.rkey = rkey;
	return -ibv_post_send(c->id->qp, &wr, &bad);
}

static int rd_setup(rd_conn *c)
{
	struct ibv_context *v = c->id->verbs;
	if (!(c->pd = ibv_alloc_pd(v)) || !(c->ch = ibv_create_comp_channel(v)) ||
	    !(c->cq = ibv_create_cq(v, c->nrecv + c->nsend + c->nbuf * 16 + 8, NULL, c->ch, 0)))
		return err();
	struct ibv_qp_init_attr a = { .send_cq = c->cq, .recv_cq = c->cq, .qp_type = IBV_QPT_RC,
		.cap = { .max_send_wr = c->nsend + c->nbuf * 16 + 4, .max_recv_wr = c->nrecv + 4, .max_send_sge = 1, .max_recv_sge = 1 } };
	if (rdma_create_qp(c->id, c->pd, &a))
		return err();
	c->rbuf = malloc((size_t)c->nrecv * c->rsize);
	c->sbuf = malloc((size_t)c->nsend * c->ssize);
	c->bmr = calloc(c->nbuf, sizeof(*c->bmr));
	c->bbuf = calloc(c->nbuf, sizeof(*c->bbuf));
	if (!c->rbuf || !c->sbuf || !c->bmr || !c->bbuf)
		return -ENOMEM;
	if (!(c->rmr = ibv_reg_mr(c->pd, c->rbuf, (size_t)c->nrecv * c->rsize, IBV_ACCESS_LOCAL_WRITE)) ||
	    !(c->smr = ibv_reg_mr(c->pd, c->sbuf, (size_t)c->nsend * c->ssize, 0)))
		return err();
	for (int i = 0; i < c->nrecv; i++) {
		int rc = rd_post_recv(c, i);
		if (rc)
			return rc;
	}
	return -ibv_req_notify_cq(c->cq, 0);
}

static int min3(int a, int b, int c) { int m = a < b ? a : b; return m < c ? m : c; }

int rd_event_next(struct rdma_event_channel *ch, int timeout_ms, int nrecv, int rsize, int nsend, int ssize, int nbuf, int bsize, rd_event *out)
{
	struct pollfd p = { .fd = ch->fd, .events = POLLIN };
	out->type = 0;
	out->conn = NULL;
	int n = poll(&p, 1, timeout_ms);
	if (n <= 0)
		return n < 0 && errno != EINTR ? err() : 0;
	struct rdma_cm_event *ev;
	if (rdma_get_cm_event(ch, &ev))
		return err();
	if (ev->event == RDMA_CM_EVENT_CONNECT_REQUEST) {
		rd_conn *c = calloc(1, sizeof(*c));
		struct ibv_device_attr da;
		if (!c) {
			rdma_ack_cm_event(ev);
			return -ENOMEM;
		}
		c->id = ev->id;
		c->id->context = c;
		c->nrecv = nrecv, c->rsize = rsize, c->nsend = nsend, c->ssize = ssize, c->nbuf = nbuf, c->bsize = bsize;
		/* the depths in the event are those this side may use; iWARP peers also send them as private data */
		int in = ev->param.conn.responder_resources, depth = ev->param.conn.initiator_depth;
		if (!depth && ev->param.conn.private_data_len >= 8) {
			uint32_t v;
			memcpy(&v, ev->param.conn.private_data, 4);
			depth = ntohl(v) > 128 ? 0 : (int)ntohl(v);
		}
		if (ibv_query_device(c->id->verbs, &da) == 0) {
			c->rd_in = min3(in, da.max_qp_rd_atom, 32);
			c->rd_out = min3(depth ? depth : 1, da.max_qp_init_rd_atom, 32);
		}
		int rc = rd_setup(c);
		rdma_ack_cm_event(ev);
		if (rc) {
			rdma_reject(c->id, NULL, 0);
			rd_free(c);
			return 0; /* this connection failed, keep listening */
		}
		out->type = 1;
		out->conn = c;
		return 0;
	}
	if (ev->event == RDMA_CM_EVENT_DISCONNECTED || ev->event == RDMA_CM_EVENT_CONNECT_ERROR ||
	    ev->event == RDMA_CM_EVENT_UNREACHABLE || ev->event == RDMA_CM_EVENT_REJECTED) {
		out->type = 2;
		out->conn = ev->id->context;
	}
	rdma_ack_cm_event(ev);
	return 0;
}

int rd_accept(rd_conn *c)
{
	struct rdma_conn_param p = { .responder_resources = c->rd_in, .initiator_depth = c->rd_out, .rnr_retry_count = 7 };
	return rdma_accept(c->id, &p) ? err() : 0;
}

int rd_poll(rd_conn *c, rd_wc *out, int max, int timeout_ms)
{
	struct ibv_wc wc[32];
	if (max > 32)
		max = 32;
	int n = ibv_poll_cq(c->cq, max, wc);
	if (n == 0) {
		struct pollfd p = { .fd = c->ch->fd, .events = POLLIN };
		if (poll(&p, 1, timeout_ms) > 0) {
			struct ibv_cq *cq;
			void *ctx;
			if (ibv_get_cq_event(c->ch, &cq, &ctx))
				return err();
			ibv_ack_cq_events(cq, 1);
			if (ibv_req_notify_cq(cq, 0))
				return err();
			n = ibv_poll_cq(c->cq, max, wc);
		}
	}
	for (int i = 0; i < n; i++) {
		out[i].id = wc[i].wr_id;
		out[i].status = wc[i].status;
		out[i].len = wc[i].byte_len;
	}
	return n < 0 ? -EIO : n;
}

void rd_disconnect(rd_conn *c) { rdma_disconnect(c->id); }

void rd_free(rd_conn *c)
{
	if (c->id->qp)
		rdma_destroy_qp(c->id);
	for (int i = 0; i < c->nbuf; i++) {
		if (c->bmr && c->bmr[i])
			ibv_dereg_mr(c->bmr[i]);
		if (c->bbuf)
			free(c->bbuf[i]);
	}
	if (c->rmr)
		ibv_dereg_mr(c->rmr);
	if (c->smr)
		ibv_dereg_mr(c->smr);
	if (c->cq)
		ibv_destroy_cq(c->cq);
	if (c->ch)
		ibv_destroy_comp_channel(c->ch);
	if (c->pd)
		ibv_dealloc_pd(c->pd);
	rdma_destroy_id(c->id);
	free(c->rbuf);
	free(c->sbuf);
	free(c->bmr);
	free(c->bbuf);
	free(c);
}

void rd_addr(rd_conn *c, int peer, char *ip, int iplen, int *port)
{
	struct sockaddr_in *a = (struct sockaddr_in *)(peer ? rdma_get_peer_addr(c->id) : rdma_get_local_addr(c->id));
	inet_ntop(AF_INET, &a->sin_addr, ip, iplen);
	*port = ntohs(a->sin_port);
}

// rd_capable: 1 if an RDMA device serves this local address (binding selects the device)
int rd_capable(const char *ip)
{
	struct addrinfo hint = { .ai_flags = AI_NUMERICHOST }, *ai = NULL;
	struct rdma_event_channel *ch;
	struct rdma_cm_id *id = NULL;
	int ok = 0;

	if (rd_load() || getaddrinfo(ip, NULL, &hint, &ai))
		return 0;
	ch = rdma_create_event_channel();
	if (ch && !rdma_create_id(ch, &id, NULL, RDMA_PS_TCP))
		ok = !rdma_bind_addr(id, ai->ai_addr) && id->verbs;
	if (id)
		rdma_destroy_id(id);
	if (ch)
		rdma_destroy_event_channel(ch);
	freeaddrinfo(ai);
	return ok;
}