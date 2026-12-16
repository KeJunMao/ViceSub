#include "signals.h"
#include <string.h>

enum { QUERY_MS = 350, LOAD_MS = 450, SETTLE_MS = 70, SEARCH_MS = 32, WAIT_LIMIT_MS = 15000, STALL_MS = 180 };

static Selection *selection(Signals *signals, uint32_t address, uint64_t now, bool lookup)
{
    Selection *oldest = signals->recent;
    for (unsigned index = 0; index < sizeof signals->recent / sizeof *signals->recent; ++index) {
        Selection *item = signals->recent + index;
        if (item->lookups && item->address == address && now - item->first <= (lookup ? QUERY_MS : LOAD_MS)) {
            item->lookups += lookup;
            return item;
        }
        if (item->order < oldest->order)
            oldest = item;
    }
    if (!lookup)
        return NULL;
    *oldest = (Selection){.first = now, .order = ++signals->serial, .address = address, .lookups = 1};
    return oldest;
}

static void remove_item(Signals *signals, unsigned index)
{
    Transmission *item = signals->dispatch + index;
    memmove(item, item + 1, (--signals->count - index) * sizeof *item);
}

static Transmission *reserve(Signals *signals, uint64_t order)
{
    if (signals->count == sizeof signals->dispatch / sizeof *signals->dispatch)
        return NULL;
    unsigned index = signals->count++;
    while (index && signals->dispatch[index - 1].order > order) {
        signals->dispatch[index] = signals->dispatch[index - 1];
        --index;
    }
    return signals->dispatch + index;
}

void signals_receive(Signals *signals, Catalog *catalog, Request request, uint64_t now, Report report)
{
    static Recording metadata;
    if (request.address == UINT32_MAX)
        return;
    if (request.stage == LOOKUP) {
        Selection *recent = selection(signals, request.address, now, true);
        for (unsigned index = 0; index < signals->count; ++index) {
            Transmission *item = signals->dispatch + index;
            if (item->order == recent->order && item->settle && now <= item->settle)
                item->lookups = recent->lookups;
        }
        return;
    }
    if (!catalog_read(catalog, request.address, &metadata))
        return;
    if (metadata.kind == RADIO && request.stage != BOUND) {
        signals->radio_time = now;
        signals->radio_source = request.address;
        if (report)
            report("[ViceSubNative] radio-source t=%llu stream=%08x address=%08x",
                   now, request.stream, request.address);
        return;
    }
    if (metadata.kind < CENTRAL || metadata.kind > OFFICER_RADIO)
        return;
    Selection *recent = selection(signals, request.address, now, false);
    unsigned lookups = recent ? recent->lookups : 0;
    if (request.stage == BOUND) {
        for (unsigned index = 0; index < signals->count; ++index) {
            Request other = signals->dispatch[index].request;
            if (other.stage == BOUND && other.channel == request.channel) {
                if (other.address == request.address && other.bank == request.bank)
                    return;
                remove_item(signals, index);
                break;
            }
        }
    }
    Transmission *item = NULL;
    for (unsigned index = 0; index < signals->count; ++index) {
        if (signals->dispatch[index].request.address == request.address) {
            item = signals->dispatch + index;
            if (request.stage == DATA && item->request.stage == DATA && now - item->loaded > LOAD_MS &&
                !item->shown && recent && recent->order != item->order) {
                remove_item(signals, index);
                item = NULL;
                break;
            }
            if (request.stage != BOUND || item->request.stage == BOUND)
                return;
            break;
        }
    }
    const char *result = "no-lookup";
    if (request.stage == BOUND || recent || signals->find_channels) {
        if (!item) {
            uint64_t order = recent ? recent->order : ++signals->serial;
            item = reserve(signals, order);
            if (item)
                *item = (Transmission){.order = order, .loaded = now, .start = now, .duration = metadata.duration,
                                       .kind = metadata.kind, .lookups = lookups};
        }
        if (item) {
            item->request = request;
            item->bound = now;
            item->settle = request.stage == BOUND || item->kind == OFFICER_RADIO ? 0 : now + SETTLE_MS;
            result = request.stage == BOUND ? "bound" : "loaded";
        } else {
            result = "capacity";
        }
    }
    if (report)
        report("[ViceSubNative] dispatch t=%llu asset=audio_%llx_%08x index=%u lookups=%u bank=%u channel=%u "
               "durationMs=%u result=%s", now, request.offset, request.stream, request.index, lookups, request.bank,
               request.channel, metadata.duration, result);
}

static const char *advance(Transmission *item, uint64_t now, enum CursorState state, uint32_t position)
{
    if (state == CURSOR_FINISHED || (item->sampled && state == CURSOR_DETACHED))
        return state == CURSOR_FINISHED ? "finished" : "detached";
    if (state == CURSOR_RUNNING && position) {
        if (item->sampled && position < item->position)
            return "rewound";
        if (position != item->position) {
            if (item->sampled && !item->playing) {
                item->playing = UINT64_MAX;
                item->estimated = false;
                item->settle = 0;
                item->start = now >= position ? now - position : 0;
            }
            item->advanced = now;
            item->sampled = true;
            item->position = position;
        }
    }
    if (now - (item->sampled ? item->advanced : item->bound) >= WAIT_LIMIT_MS)
        return state == CURSOR_DETACHED ? "unlinked" : "timeout";
    return NULL;
}

static void find_channels(Signals *signals, const Playback *player, Report report)
{
    uint64_t now = player->now;
    if (!signals->find_channels || now < signals->next_search)
        return;
    Transmission *pending[DISPATCH_LIMIT];
    Request *requests[DISPATCH_LIMIT];
    unsigned length = 0;
    for (unsigned index = 0; index < signals->count; ++index) {
        Transmission *item = signals->dispatch + index;
        if (item->request.stage != DATA || !(player->enabled & (1u << item->kind)) ||
            now - item->loaded >= WAIT_LIMIT_MS)
            continue;
        pending[length] = item;
        requests[length++] = &item->request;
    }
    if (!length)
        return;
    signals->next_search = now + SEARCH_MS;
    if (!signals->find_channels(requests, length)) {
        ++signals->failures;
        return;
    }
    signals->failures = 0;
    for (unsigned index = 0; index < length; ++index) {
        Transmission *item = pending[index];
        Request *request = requests[index];
        item->scanned = true;
        item->estimated = false;
        if (request->stage != BOUND)
            continue;
        item->bound = now;
        item->linked = true;
        if (report)
            report("[ViceSubNative] dispatch t=%llu asset=audio_%llx_%08x bank=%u channel=%u waitMs=%llu result=linked",
                   now, request->offset, request->stream, request->bank, request->channel, now - item->loaded);
    }
}

static void show(Signals *signals, Transmission *item, uint64_t now, uint32_t position, Report report)
{
    if (item->shown && (!item->playing || item->confirmed))
        return;
    bool corrected = item->shown;
    item->shown = true;
    item->confirmed = item->playing != 0;
    if (item->confirmed && item->order > signals->last_played)
        signals->last_played = item->order;
    signals->estimates += item->estimated;
    signals->plays += item->confirmed;
    Request request = item->request;
    if (report)
        report("[ViceSubNative] dispatch t=%llu asset=audio_%llx_%08x lookups=%u order=%llu channel=%u "
               "waitMs=%llu positionMs=%u corrected=%u result=%s role=%s", now, request.offset, request.stream, item->lookups,
               item->order, request.channel, now - item->loaded, position, (unsigned)corrected,
               item->estimated ? "estimated" : "playing", item->kind == OFFICER_RADIO ? "officer-radio" :
               item->kind == CENTRAL ? "central" : item->kind == HELI ? "air" : "aviation");
}

static void add_sample(Signals *signals, DispatchSample *samples, unsigned *used, DispatchSample sample)
{
    if (sample.id <= signals->displaced_through)
        return;
    unsigned slot = 0;
    while (slot < *used && samples[slot].id < sample.id)
        ++slot;
    if (*used == DISPATCH_ROWS) {
        if (!slot) {
            signals->displaced_through = sample.id;
            return;
        }
        signals->displaced_through = samples[0].id;
        --*used;
        memmove(samples, samples + 1, *used * sizeof *samples);
        --slot;
    }
    memmove(samples + slot + 1, samples + slot, (*used - slot) * sizeof *samples);
    samples[slot] = sample;
    ++*used;
}

void signals_dispatch(Signals *signals, Playback *player, Catalog *catalog, bool incident, ReadCursor read, Report report)
{
    Transmission *active[DISPATCH_LIMIT], *fallback = NULL;
    unsigned count = 0;
    uint64_t now = player->now, next_start = 0;
    find_channels(signals, player, report);
    for (unsigned index = 0; index < signals->count;) {
        Transmission *item = signals->dispatch + index;
        Request *request = &item->request;
        const char *reason = NULL;
        bool unavailable = !signals->find_channels || (!item->scanned && signals->failures >= 4 &&
                                                       now - item->loaded >= 350);
        if (item->settle && now >= item->settle && unavailable) {
            item->settle = 0;
            if (item->lookups < 2)
                reason = "single-lookup";
            else {
                item->estimated = true;
                if (signals->find_channels)
                    item->start = now;
            }
        }
        if (!(player->enabled & (1u << item->kind)))
            reason = "disabled";
        if (!incident && item->estimated)
            reason = "no-incident";
        if (!reason && request->stage == DATA && !item->estimated && now - item->loaded >= WAIT_LIMIT_MS) {
            reason = "not-played";
            ++signals->expired;
        }
        if (item->estimated && item->order < signals->last_played)
            reason = "superseded";
        enum CursorState state = CURSOR_IDLE;
        if (!reason && request->stage == BOUND) {
            uint32_t position = 0;
            state = read(request, &position);
            if (item->linked && !item->playing &&
                (state != CURSOR_RUNNING || (item->sampled && position < item->position))) {
                request->stage = DATA;
                item->linked = item->sampled = false;
                item->position = 0;
            } else {
                reason = advance(item, now, state, position);
            }
            if (!reason && item->playing && !incident && item->kind != OFFICER_RADIO &&
                (!item->confirmed || item->displaced || now - item->advanced >= STALL_MS))
                reason = "no-incident";
        }
        if (item->estimated && !item->shown && item->start < next_start)
            item->start = next_start;
        uint64_t elapsed = item->estimated ? (now > item->start ? now - item->start : 0) : item->position;
        if (!reason && elapsed >= (uint64_t)item->duration + player->delay)
            reason = "caption-end";
        if (reason) {
            if (report)
                report("[ViceSubNative] dispatch t=%llu asset=audio_%llx_%08x lookups=%u ageMs=%llu "
                       "positionMs=%llu result=%s progressed=%u", now, request->offset, request->stream, item->lookups,
                       now - item->loaded, elapsed, reason, (unsigned)(item->playing != 0));
            remove_item(signals, index);
            continue;
        }
        if (item->estimated || item->playing)
            next_start = item->start + item->duration;
        if (item->playing && !item->displaced && state == CURSOR_RUNNING && now - item->advanced < STALL_MS) {
            unsigned rank = count++;
            while (rank && (active[rank - 1]->playing > item->playing ||
                   (active[rank - 1]->playing == item->playing && active[rank - 1]->position < item->position))) {
                active[rank] = active[rank - 1];
                --rank;
            }
            active[rank] = item;
        } else if (!fallback && item->estimated && now >= item->start && elapsed >= player->delay) {
            fallback = item;
        }
        ++index;
    }
    DispatchSample samples[DISPATCH_ROWS];
    unsigned used = 0;
    for (unsigned index = 0; index < signals->count; ++index) {
        Transmission *item = signals->dispatch + index;
        if (item->kind != OFFICER_RADIO || !item->playing)
            continue;
        for (unsigned slot = 0; slot < player->call_count; ++slot) {
            OfficerCall *call = player->calls + slot;
            if (item->request.address != call->address)
                continue;
            call->tracked = true;
            item->speaker = call->speaker;
            if (item->playing == UINT64_MAX)
                item->playing = call->id;
        }
    }
    for (unsigned index = 0; index < count; ++index) {
        Transmission *item = active[index];
        if (item->playing == UINT64_MAX)
            item->playing = ++player->next_dispatch;
        if (item->position < player->delay)
            continue;
        uint32_t position = item->position - player->delay;
        add_sample(signals, samples, &used, (DispatchSample){item->playing, item->request.address,
                                                            position, item->speaker});
    }
    for (unsigned slot = 0; slot < player->call_count; ++slot) {
        const OfficerCall *call = player->calls + slot;
        if (call->tracked || now < call->start + player->delay || !(player->enabled & (1u << OFFICER_RADIO)))
            continue;
        uint32_t position = (uint32_t)(now - call->start) - player->delay;
        add_sample(signals, samples, &used, (DispatchSample){call->id, call->address, position, call->speaker});
    }
    for (unsigned index = 0; index < count; ++index) {
        Transmission *item = active[index];
        item->displaced = item->playing <= signals->displaced_through;
        if (!item->displaced && item->position >= player->delay)
            show(signals, item, now, item->position - player->delay, report);
    }
    if (!count && !used && fallback) {
        uint32_t position = (uint32_t)(now - fallback->start) - player->delay;
        samples[used++] = (DispatchSample){.id = fallback->order, .address = fallback->request.address, .position = position};
        show(signals, fallback, now, position, report);
    }
    playback_dispatch(player, catalog, samples, used);
}
