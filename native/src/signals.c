#include "signals.h"
#include <string.h>

enum { QUERY_MS = 350, LOAD_MS = 450, SETTLE_MS = 70, SEARCH_MS = 32, WAIT_LIMIT_MS = 15000,
       STALL_MS = 180, OFFICER_WAIT_MS = 160, INCIDENT_END_MS = 750 };

enum OfficerRoute signals_route(const SpeechDetails *details)
{
    const uint32_t radio_tag = 0xb6435a42;
    if (details->tag_count > sizeof details->tags / sizeof *details->tags)
        return ROUTE_UNKNOWN;
    enum OfficerRoute route = ROUTE_UNKNOWN;
    for (unsigned index = 0; index < details->tag_count; ++index) {
        uint32_t tag = details->tags[index];
        if (tag == radio_tag)
            return ROUTE_RADIO;
        if (tag && tag != UINT32_MAX)
            route = ROUTE_FIELD;
    }
    return route;
}

enum Category signals_role(enum Category kind, enum OfficerRoute route, uint32_t context, bool dispatched)
{
    if (kind != OFFICER && kind != OFFICER_RADIO)
        return kind;
    if (route != ROUTE_UNKNOWN)
        return route == ROUTE_RADIO ? OFFICER_RADIO : OFFICER;
    const uint32_t report_body_found = 0x322c9088;
    const uint32_t report_en_route = 0x2aafd627;
    const uint32_t shots_fired = 0x46fe912e;
    const uint32_t request_visual = 0x08c14493;
    if (context == report_body_found || context == report_en_route ||
        (dispatched && (context == shots_fired || context == request_visual)))
        return OFFICER_RADIO;
    return kind;
}

bool signals_output(const Transmission *item, uint64_t now)
{
    return item && item->playing && item->output && now - item->advanced < STALL_MS;
}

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

static Transmission *reserve(Signals *signals, uint64_t order, enum Category kind, enum Stage stage)
{
    unsigned uncertain = 0, first = DISPATCH_LIMIT;
    for (unsigned slot = 0; slot < signals->count; ++slot) {
        const Transmission *item = signals->dispatch + slot;
        if (item->kind == OFFICER) {
            if (first == DISPATCH_LIMIT && item->request.stage == DATA)
                first = slot;
            ++uncertain;
        }
    }
    if (signals->count == DISPATCH_LIMIT || (kind == OFFICER && uncertain >= DISPATCH_ROWS)) {
        if (first == DISPATCH_LIMIT || (kind == OFFICER && stage != BOUND))
            return NULL;
        remove_item(signals, first);
    }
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
    if (!catalog_read(catalog, request.address, &metadata)) {
        if (signals->decision)
            signals->decision(&request, CATEGORY_COUNT, now, "decode-error");
        return;
    }
    if (request.stage == BOUND && request.voice)
        metadata.kind = signals_role(metadata.kind, ROUTE_UNKNOWN, request.context, false);
    if (metadata.kind == RADIO && request.stage != BOUND) {
        signals->radio_time = now;
        signals->radio_source = request.address;
        if (report)
            report("[ViceSubNative] radio-source t=%llu stream=%08x address=%08x",
                   now, request.stream, request.address);
        return;
    }
    if (metadata.kind < OFFICER || metadata.kind > OFFICER_RADIO ||
        (metadata.kind == OFFICER && !signals->find_channels && request.stage != BOUND))
        return;
    Selection *recent = selection(signals, request.address, now, false);
    unsigned lookups = recent ? recent->lookups : 0;
    if (request.stage == BOUND) {
        for (unsigned index = 0; index < signals->count; ++index) {
            Request other = signals->dispatch[index].request;
            if (other.stage == BOUND && other.channel == request.channel) {
                if (other.bank == request.bank && other.index == request.index &&
                    playback_same_speech(other.address, other.voice, request.address, request.voice) &&
                    (!other.context || !request.context || other.context == request.context)) {
                    if (!other.voice && request.voice && request.query_hash) {
                        signals->dispatch[index].request = request;
                        signals->dispatch[index].kind = metadata.kind;
                    }
                    return;
                }
                remove_item(signals, index);
                break;
            }
        }
    }
    Transmission *item = NULL;
    for (unsigned index = 0; index < signals->count; ++index) {
        const Request *other = &signals->dispatch[index].request;
        if (playback_same_speech(other->address, other->voice, request.address, request.voice)) {
            item = signals->dispatch + index;
            if (request.stage == DATA && item->request.stage == DATA && now - item->loaded > LOAD_MS &&
                !item->shown && recent && recent->order != item->order) {
                remove_item(signals, index);
                item = NULL;
                break;
            }
            if (request.stage != BOUND || item->playing)
                return;
            item->sampled = item->linked = false;
            item->mixed = item->output = item->waiting_mix = false;
            item->estimated = item->estimated && item->shown;
            item->position = 0;
            break;
        }
    }
    const char *result = "no-lookup";
    if (request.stage == BOUND || recent || signals->find_channels) {
        if (!item) {
            uint64_t order = recent ? recent->order : ++signals->serial;
            item = reserve(signals, order, metadata.kind, request.stage);
            if (item)
                *item = (Transmission){.order = order, .loaded = now, .start = now, .duration = metadata.duration,
                                       .kind = metadata.kind, .lookups = lookups};
        }
        if (item) {
            item->request = request;
            item->kind = metadata.kind;
            item->bound = now;
            item->settle = request.stage == BOUND || item->kind == OFFICER_RADIO || item->kind == OFFICER
                ? 0 : now + SETTLE_MS;
            result = request.stage == BOUND ? "bound" : "loaded";
        } else {
            result = "capacity";
        }
    }
    if (report)
        report("[ViceSubNative] dispatch t=%llu asset=audio_%llx_%08x index=%u lookups=%u bank=%u channel=%u "
               "durationMs=%u result=%s", now, request.offset, request.stream, request.index, lookups, request.bank,
               request.channel, metadata.duration, result);
    if (signals->decision)
        signals->decision(&request, metadata.kind, now, result);
}

static const char *advance(Transmission *item, uint64_t now, enum CursorState state, CursorSample sample)
{
    uint32_t position = sample.position;
    if (state == CURSOR_FINISHED || (item->sampled && state == CURSOR_DETACHED))
        return state == CURSOR_FINISHED ? "finished" : "detached";
    if (state == CURSOR_IDLE)
        item->mixed = item->output = false;
    if (state == CURSOR_RUNNING && position) {
        if (item->sampled && position < item->position)
            return "rewound";
        if (position != item->position) {
            bool mixed = (sample.format & CURSOR_MIXED) != 0;
            item->output = item->mixed && mixed;
            item->mixed = mixed;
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

static const char *check_output(Signals *signals, Transmission *item, uint64_t now, uint32_t format,
                                bool incident, bool waiting_field)
{
    bool requires_incident = item->kind == OFFICER ||
        (item->kind >= CENTRAL && item->kind <= AVIATION && !signals->allow_unflagged);
    bool central_mix = item->kind == CENTRAL && !incident && requires_incident && format;
    bool officer_mix = (item->kind == OFFICER || item->kind == OFFICER_RADIO) && format;
    if (!item->confirmed) {
        bool waiting = (central_mix || officer_mix) && !item->output;
        if (waiting && !item->waiting_mix && signals->decision)
            signals->decision(&item->request, item->kind, now, "waiting-mix");
        item->waiting_mix = waiting;
    }
    if (waiting_field || incident || !requires_incident || central_mix)
        return NULL;
    if (item->kind == CENTRAL && !item->confirmed && !item->closing && signals->last_incident &&
        now - signals->last_incident <= INCIDENT_END_MS && now - item->loaded <= INCIDENT_END_MS &&
        item->advanced == now) {
        item->closing = true;
        signals->last_incident = 0;
    }
    if ((!item->confirmed && !item->closing) || item->displaced || now - item->advanced >= STALL_MS)
        return "no-incident";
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
        if (signals->decision)
            signals->decision(request, item->kind, now, "linked");
        if (report)
            report("[ViceSubNative] dispatch t=%llu asset=audio_%llx_%08x bank=%u channel=%u waitMs=%llu result=linked",
                   now, request->offset, request->stream, request->bank, request->channel, now - item->loaded);
    }
}

static void show(Signals *signals, Transmission *item, uint64_t now, uint32_t position, bool incident, Report report)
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
    if (signals->decision)
        signals->decision(&request, item->kind, now,
                          item->kind == OFFICER ? "officer-channel" : item->closing ? "incident-end" :
                          !incident && item->kind == CENTRAL && item->output ? "mixed-output" :
                          item->estimated ? "estimated" : "playing");
    if (report)
        report("[ViceSubNative] dispatch t=%llu asset=audio_%llx_%08x lookups=%u order=%llu channel=%u "
               "waitMs=%llu positionMs=%u corrected=%u result=%s role=%s mixed=%u", now, request.offset, request.stream, item->lookups,
               item->order, request.channel, now - item->loaded, position, (unsigned)corrected,
               item->estimated ? "estimated" : "playing", item->kind == OFFICER_RADIO ? "officer-radio" :
               item->kind == OFFICER ? "officer-channel" : item->kind == CENTRAL ? "central" :
               item->kind == HELI ? "air" : "aviation", (unsigned)item->output);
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
    if (incident)
        signals->last_incident = now;
    find_channels(signals, player, report);
    for (unsigned index = 0; index < signals->count;) {
        Transmission *item = signals->dispatch + index;
        Request *request = &item->request;
        const char *reason = NULL;
        if (item->kind == OFFICER && request->stage == BOUND) {
            for (unsigned slot = 0; slot < player->call_count; ++slot) {
                const OfficerCall *call = player->calls + slot;
                if (!playback_same_speech(call->address, call->voice, request->address, request->voice))
                    continue;
                item->kind = OFFICER_RADIO;
                if (signals->decision)
                    signals->decision(request, item->kind, now, call->tagged ? "tag-radio" : "context-radio");
                break;
            }
        }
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
        bool waiting_field = false;
        if (!reason && request->stage == BOUND) {
            CursorSample sample = {0};
            state = read(request, &sample);
            bool detached = state == CURSOR_DETACHED && signals->find_channels &&
                            (item->sampled || now - item->bound >= SEARCH_MS);
            if (!item->playing && (detached || (item->linked &&
                (state != CURSOR_RUNNING || (item->sampled && sample.position < item->position))))) {
                if (signals->decision)
                    signals->decision(request, item->kind, now, "rescan");
                request->stage = DATA;
                item->linked = item->sampled = false;
                item->mixed = item->output = item->waiting_mix = false;
                item->position = 0;
            } else {
                reason = advance(item, now, state, sample);
            }
            if (!reason && (item->kind == OFFICER || item->kind == OFFICER_RADIO) && item->sampled) {
                const FieldSpeech *field = playback_field(player, request->address, request->voice);
                waiting_field = field && field->waiting;
                if (field && !waiting_field)
                    reason = "field-speech";
            }
            if (!reason && item->playing && state == CURSOR_RUNNING)
                reason = check_output(signals, item, now, sample.format, incident, waiting_field);
        }
        if (item->estimated && !item->shown && item->start < next_start)
            item->start = next_start;
        uint64_t elapsed = item->estimated ? (now > item->start ? now - item->start : 0) : item->position;
        if (!reason && elapsed >= (uint64_t)item->duration + player->delay)
            reason = "caption-end";
        if (reason) {
            if (signals->decision)
                signals->decision(request, item->kind, now, reason);
            if (report)
                report("[ViceSubNative] dispatch t=%llu asset=audio_%llx_%08x lookups=%u ageMs=%llu "
                       "positionMs=%llu result=%s progressed=%u", now, request->offset, request->stream, item->lookups,
                       now - item->loaded, elapsed, reason, (unsigned)(item->playing != 0));
            remove_item(signals, index);
            continue;
        }
        if (waiting_field) {
            ++index;
            continue;
        }
        if (item->estimated || item->playing)
            next_start = item->start + item->duration;
        if (item->playing && !item->displaced && !item->waiting_mix &&
            state == CURSOR_RUNNING && now - item->advanced < STALL_MS &&
            (item->kind != OFFICER || now - item->bound >= OFFICER_WAIT_MS)) {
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
            if (!playback_same_speech(call->address, call->voice, item->request.address, item->request.voice))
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
                                                            position, item->speaker, item->request.voice});
    }
    for (unsigned slot = 0; slot < player->call_count; ++slot) {
        const OfficerCall *call = player->calls + slot;
        if (call->tracked || now < call->start + player->delay || !(player->enabled & (1u << OFFICER_RADIO)))
            continue;
        uint32_t position = (uint32_t)(now - call->start) - player->delay;
        add_sample(signals, samples, &used, (DispatchSample){call->id, call->address, position, call->speaker, call->voice});
    }
    for (unsigned index = 0; index < count; ++index) {
        Transmission *item = active[index];
        item->displaced = item->playing <= signals->displaced_through;
        if (item->displaced && signals->decision)
            signals->decision(&item->request, item->kind, now, "displaced");
        if (!item->displaced && item->position >= player->delay)
            show(signals, item, now, item->position - player->delay, incident, report);
    }
    if (!count && !used && fallback) {
        uint32_t position = (uint32_t)(now - fallback->start) - player->delay;
        samples[used++] = (DispatchSample){.id = fallback->order, .address = fallback->request.address, .position = position};
        show(signals, fallback, now, position, incident, report);
    }
    playback_dispatch(player, catalog, samples, used);
}
