<template>
  <div class="starlink">
    <tlt-card :title="$t('Starlink dish')">
      <p v-if="statusError" class="sl-error">
        {{ $t("Dish not reachable") }} ({{ dish }}): {{ statusError }}
      </p>
      <template v-else-if="status">
        <div class="sl-state" :class="status.outage ? 'sl-bad' : 'sl-good'">
          {{ status.outage ? $t("Outage") + ": " + status.outage.cause : $t("Connected") }}
          <span v-if="status.outage" class="sl-muted">
            ({{ status.outage.duration_s.toFixed(1) }} s)
          </span>
        </div>
        <div class="sl-tiles">
          <div v-for="t in tiles" :key="t.label" class="sl-tile">
            <div class="sl-tile-value">{{ t.value }}</div>
            <div class="sl-tile-label">{{ t.label }}</div>
          </div>
        </div>
        <div v-if="status.alerts.length" class="sl-alerts">
          <span v-for="a in status.alerts" :key="a" class="sl-chip">{{ a.replace(/_/g, " ") }}</span>
        </div>
      </template>
      <p v-else class="sl-muted">{{ $t("Loading...") }}</p>
      <p class="sl-muted sl-small">
        {{ $t("Updated") }}: {{ updatedAt || "-" }}
        <tlt-button @click="refreshAll">{{ $t("Refresh") }}</tlt-button>
      </p>
    </tlt-card>

    <tlt-card :title="$t('Last 5 minutes')">
      <p v-if="historyError" class="sl-error">{{ historyError }}</p>
      <div v-else class="sl-charts">
        <div v-for="c in charts" :key="c.title" class="sl-chart">
          <div class="sl-chart-title">
            {{ c.title }}
            <span v-for="s in c.series" :key="s.name" class="sl-legend" :style="{ color: s.color }">
              ● {{ s.name }} {{ fmt(last(s.values), c.unit) }}
            </span>
          </div>
          <svg :viewBox="`0 0 ${W} ${H}`" preserveAspectRatio="none" class="sl-svg">
            <line v-for="g in 3" :key="g" x1="0" :x2="W" :y1="(H * g) / 4" :y2="(H * g) / 4" class="sl-grid" />
            <polyline
              v-for="s in c.series"
              :key="s.name"
              :points="points(s.values, c.max)"
              :stroke="s.color"
              fill="none"
              stroke-width="1.5"
              vector-effect="non-scaling-stroke"
            />
          </svg>
          <div class="sl-axis">
            <span>-5 {{ $t("min") }}</span><span>{{ $t("max") }} {{ fmt(c.max, c.unit) }}</span><span>{{ $t("now") }}</span>
          </div>
        </div>
      </div>
    </tlt-card>

    <tlt-card :title="$t('Obstruction map')">
      <p v-if="mapError" class="sl-error">{{ mapError }}</p>
      <div v-else class="sl-map-row">
        <canvas ref="mapCanvas" class="sl-map" width="246" height="246"></canvas>
        <div class="sl-muted sl-small">
          <p>{{ $t("Sky seen by the dish (zenith in the centre, horizon at the edge).") }}</p>
          <p><span class="sl-sw" style="background:#2ca02c"></span>{{ $t("clear") }}
            <span class="sl-sw" style="background:#d62728"></span>{{ $t("obstructed") }}
            <span class="sl-sw sl-sw-empty"></span>{{ $t("no data yet") }}</p>
          <p v-if="map">{{ map.rows }}×{{ map.cols }}, {{ $t("frame") }} {{ map.frame }},
            {{ $t("min. elevation") }} {{ map.min_elevation_deg.toFixed(0) }}°</p>
          <tlt-button @click="loadMap">{{ $t("Refresh map") }}</tlt-button>
        </div>
      </div>
    </tlt-card>

    <tlt-card v-if="status" :title="$t('Device')">
      <table class="sl-table">
        <tr v-for="r in deviceRows" :key="r[0]">
          <td>{{ r[0] }}</td><td>{{ r[1] }}</td>
        </tr>
      </table>
      <div class="sl-actions">
        <tlt-button @click="act('reboot', $t('Reboot the Starlink dish? Internet is lost for a few minutes.'))">
          {{ $t("Reboot dish") }}
        </tlt-button>
        <tlt-button v-if="!status.stow_requested" @click="act('stow', $t('Stow the dish (flat, for transport)? Internet stops until unstowed.'))">
          {{ $t("Stow") }}
        </tlt-button>
        <tlt-button v-else @click="act('unstow', '')">{{ $t("Unstow") }}</tlt-button>
      </div>
    </tlt-card>

    <tlt-card :title="$t('Events')">
      <p v-if="!events.monitor" class="sl-muted">{{ $t("The background monitor is off - enable it below to record outages and alerts.") }}</p>
      <table v-else-if="events.list.length" class="sl-table">
        <tr v-for="(e, i) in events.list.slice(0, 50)" :key="i">
          <td>{{ new Date(e.ts * 1000).toLocaleString() }}</td>
          <td :class="eventClass(e.event)">{{ e.event.replace(/_/g, " ") }}</td>
          <td>{{ e.detail }}</td>
        </tr>
      </table>
      <p v-else class="sl-muted">{{ $t("No events yet.") }}</p>
    </tlt-card>

    <tlt-form ref="settingsForm" :model="settings" custom-save sid="main" :title="$t('Connection to the dish')">
      <tlt-form-item-input v-model="settings.host" :label="$t('Dish address')" prop="host" maxlength="253" required />
      <tlt-form-item-input
        v-model="settings.port"
        :label="$t('Port')"
        :help="$t('9200 = gRPC (HTTP/2), 9201 = gRPC-Web')"
        prop="port"
        required
      />
      <tlt-form-item-input v-model="settings.timeout" :label="$t('Timeout, s')" prop="timeout" required />
      <tlt-form-model-item :label="$t('Use gRPC-Web')" element-id="web">
        <input id="web" v-model="settings.webBool" type="checkbox" />
      </tlt-form-model-item>
      <tlt-form-model-item :label="$t('Background monitor')" element-id="monitor">
        <input id="monitor" v-model="settings.monitorBool" type="checkbox" />
      </tlt-form-model-item>
      <tlt-form-item-input v-model="settings.interval" :label="$t('Poll interval, s')" prop="interval" />
      <tlt-form-item-input
        v-model="settings.sms_number"
        :label="$t('SMS on events to')"
        :help="$t('Uses the router modem; empty = no SMS')"
        prop="sms_number"
      />
      <tlt-form-item-input
        v-model="settings.sms_events"
        :label="$t('SMS events')"
        :help="$t('outage_start outage_end dish_unreachable dish_reachable alert_on alert_off dish_rebooted')"
        prop="sms_events"
      />
      <tlt-form-item-input
        v-model="settings.hook"
        :label="$t('Hook script')"
        :help="$t('Run as: script <event> <detail>')"
        prop="hook"
      />
      <tlt-form-model-item :label="$t('Save')" element-id="save">
        <tlt-button @click="save">{{ $t("Save") }}</tlt-button>
      </tlt-form-model-item>
    </tlt-form>
  </div>
</template>

<script>
// API answers {"success":true,"data":{...}}; $axios may resolve to the body or
// to the axios response depending on the vuci-ui-core version.
const unwrap = (res) => res?.data?.data ?? res?.data ?? res ?? {};

const OUTAGE_HINTS = {
  OBSTRUCTED: "obstructed view of the sky",
  NO_SCHEDULE: "no satellite scheduled",
  NO_SATS: "no satellites in view",
  BOOTING: "dish is booting",
  STOWED: "dish is stowed",
  THERMAL_SHUTDOWN: "thermal shutdown",
};

export default {
  data() {
    return {
      W: 300,
      H: 80,
      status: null,
      statusError: "",
      history: null,
      historyError: "",
      dish: "",
      updatedAt: "",
      settings: {
        host: "192.168.100.1",
        port: "9200",
        timeout: "3",
        webBool: false,
        monitorBool: true,
        interval: "10",
        sms_number: "",
        sms_events: "outage_start dish_unreachable",
        hook: "",
      },
      map: null,
      mapError: "",
      events: { monitor: true, list: [] },
      timers: [],
    };
  },
  computed: {
    tiles() {
      const s = this.status;
      const o = s.obstruction;
      return [
        { label: this.$t("PoP latency"), value: this.fmt(s.pop_ping_latency_ms, "ms") },
        { label: this.$t("Ping drop"), value: this.fmt(s.pop_ping_drop_rate * 100, "%") },
        { label: this.$t("Download"), value: this.fmt(s.downlink_throughput_bps, "bps") },
        { label: this.$t("Upload"), value: this.fmt(s.uplink_throughput_bps, "bps") },
        { label: this.$t("Obstructed"), value: this.fmt(o.fraction_obstructed * 100, "%") + (o.currently_obstructed ? " ⚠" : "") },
        { label: this.$t("Uptime"), value: this.duration(s.uptime_s) },
        { label: this.$t("GPS"), value: s.gps.valid ? `${s.gps.sats} sats` : this.$t("no fix") },
        { label: this.$t("Azimuth / elevation"), value: `${s.boresight_azimuth_deg.toFixed(1)}° / ${s.boresight_elevation_deg.toFixed(1)}°` },
      ];
    },
    deviceRows() {
      const s = this.status;
      const d = s.device;
      return [
        [this.$t("ID"), d.id],
        [this.$t("Hardware"), d.hardware_version],
        [this.$t("Software"), d.software_version],
        [this.$t("Country"), d.country_code],
        [this.$t("Boot count"), d.bootcount],
        [this.$t("Ethernet"), s.eth_speed_mbps ? `${s.eth_speed_mbps} Mbps` : "-"],
        [this.$t("Service class"), s.class_of_service],
        [this.$t("Mobility"), s.mobility_class],
        [this.$t("Software update"), s.software_update_state],
        [this.$t("SNR above noise floor"), s.is_snr_above_noise_floor ? this.$t("yes") : this.$t("no")],
        [this.$t("Outage reason"), s.outage ? `${s.outage.cause} - ${OUTAGE_HINTS[s.outage.cause] || ""}` : "-"],
        [this.$t("API version"), s.api_version],
      ];
    },
    charts() {
      const h = this.history || {};
      const lat = h.pop_ping_latency_ms || [];
      const down = h.downlink_throughput_bps || [];
      const up = h.uplink_throughput_bps || [];
      const drop = (h.pop_ping_drop_rate || []).map((v) => (v == null ? null : v * 100));
      const maxOf = (...arrs) => Math.max(1, ...arrs.flat().filter((v) => v != null && isFinite(v)));
      return [
        { title: this.$t("Latency"), unit: "ms", max: maxOf(lat), series: [{ name: "ms", color: "#1f77b4", values: lat }] },
        {
          title: this.$t("Throughput"),
          unit: "bps",
          max: maxOf(down, up),
          series: [
            { name: "↓", color: "#2ca02c", values: down },
            { name: "↑", color: "#ff7f0e", values: up },
          ],
        },
        { title: this.$t("Ping drop"), unit: "%", max: Math.max(5, maxOf(drop)), series: [{ name: "%", color: "#d62728", values: drop }] },
      ];
    },
  },
  async mounted() {
    await Promise.all([this.loadSettings(), this.refreshAll(), this.loadMap(), this.loadEvents()]);
    this.timers.push(setInterval(this.loadStatus, 3000));
    this.timers.push(setInterval(this.loadHistory, 15000));
    this.timers.push(setInterval(this.loadEvents, 10000));
    this.timers.push(setInterval(this.loadMap, 60000));
  },
  beforeUnmount() {
    this.timers.forEach(clearInterval);
  },
  methods: {
    refreshAll() {
      return Promise.all([this.loadStatus(), this.loadHistory()]);
    },
    async loadStatus() {
      try {
        const d = unwrap(await this.$axios.get("/api/starlink/status"));
        this.dish = d.dish || "";
        if (d.ok) {
          this.status = d;
          this.statusError = "";
        } else {
          this.statusError = d.error || this.$t("unknown error");
        }
        this.updatedAt = new Date().toLocaleTimeString();
      } catch {
        this.statusError = this.$t("API request failed");
      }
    },
    async loadHistory() {
      try {
        const d = unwrap(await this.$axios.get("/api/starlink/history"));
        if (d.ok) {
          this.history = d;
          this.historyError = "";
        } else {
          this.historyError = d.error || this.$t("unknown error");
        }
      } catch {
        this.historyError = this.$t("API request failed");
      }
    },
    async loadSettings() {
      try {
        const d = unwrap(await this.$axios.get("/api/starlink_c/config/main"));
        this.settings = {
          host: d.host || "192.168.100.1",
          port: d.port || "9200",
          timeout: d.timeout || "3",
          webBool: d.web === "1",
          monitorBool: d.monitor !== "0",
          interval: d.interval || "10",
          sms_number: d.sms_number || "",
          sms_events: d.sms_events || "outage_start dish_unreachable",
          hook: d.hook || "",
        };
      } catch {
        /* defaults stay */
      }
    },
    async loadMap() {
      try {
        const d = unwrap(await this.$axios.get("/api/starlink/obstruction_map"));
        if (!d.ok) {
          this.mapError = d.error || this.$t("unknown error");
          return;
        }
        this.map = d;
        this.mapError = "";
        this.$nextTick(this.drawMap);
      } catch {
        this.mapError = this.$t("API request failed");
      }
    },
    drawMap() {
      const cv = this.$refs.mapCanvas;
      const m = this.map;
      if (!cv || !m || !m.rows || !m.cols) return;
      const ctx = cv.getContext("2d");
      const cw = cv.width / m.cols;
      const ch = cv.height / m.rows;
      ctx.clearRect(0, 0, cv.width, cv.height);
      ctx.fillStyle = "#f2f2f2";
      ctx.beginPath();
      ctx.arc(cv.width / 2, cv.height / 2, cv.width / 2, 0, 2 * Math.PI);
      ctx.fill();
      for (let r = 0; r < m.rows; r++) {
        for (let c = 0; c < m.cols; c++) {
          const v = m.snr[r * m.cols + c];
          if (v == null || v < 0) continue;
          // 1 = clear sky (green) .. 0 = blocked (red)
          const red = Math.round(214 - (214 - 44) * v);
          const green = Math.round(39 + (160 - 39) * v);
          ctx.fillStyle = `rgb(${red},${green},40)`;
          ctx.fillRect(c * cw, r * ch, Math.ceil(cw), Math.ceil(ch));
        }
      }
    },
    async loadEvents() {
      try {
        const d = unwrap(await this.$axios.get("/api/starlink/events"));
        this.events = { monitor: d.monitor !== false, list: d.events || [] };
      } catch {
        /* keep the last list */
      }
    },
    eventClass(ev) {
      if (/unreachable|outage_start|alert_on/.test(ev)) return "sl-error";
      if (/reachable|outage_end|alert_off/.test(ev)) return "sl-good";
      return "";
    },
    async act(name, question) {
      if (question && !window.confirm(question)) return;
      this.$spin();
      try {
        const d = unwrap(await this.$axios.post(`/api/starlink/actions/${name}`, { data: {} }));
        if (d.ok) this.$message.success(this.$t("Done"));
        else this.$message.error(d.error || this.$t("Failed"));
        setTimeout(this.loadStatus, 1500);
      } catch {
        this.$message.error(this.$t("API request failed"));
      } finally {
        this.$spin(false);
      }
    },
    async save() {
      this.$spin();
      try {
        await this.$axios.put("/api/starlink_c/config/main", {
          data: {
            host: this.settings.host,
            port: String(this.settings.port),
            timeout: String(this.settings.timeout),
            web: this.settings.webBool ? "1" : "0",
            monitor: this.settings.monitorBool ? "1" : "0",
            interval: String(this.settings.interval),
            sms_number: this.settings.sms_number,
            sms_events: this.settings.sms_events,
            hook: this.settings.hook,
          },
        });
        this.$message.success(this.$t("Saved"));
        this.refreshAll();
        this.loadEvents();
      } catch {
        this.$message.error(this.$t("Failed to save settings"));
      } finally {
        this.$spin(false);
      }
    },
    points(values, max) {
      if (!values || values.length < 2) return "";
      const step = this.W / (values.length - 1);
      return values
        .map((v, i) => (v == null || !isFinite(v) ? null : `${(i * step).toFixed(1)},${(this.H - (v / max) * this.H).toFixed(1)}`))
        .filter(Boolean)
        .join(" ");
    },
    last(values) {
      return values && values.length ? values[values.length - 1] : null;
    },
    fmt(v, unit) {
      if (v == null || !isFinite(v)) return "-";
      if (unit === "bps") {
        if (v >= 1e6) return (v / 1e6).toFixed(1) + " Mbps";
        if (v >= 1e3) return (v / 1e3).toFixed(0) + " kbps";
        return v.toFixed(0) + " bps";
      }
      if (unit === "%") return v.toFixed(v < 10 ? 2 : 1) + " %";
      return v.toFixed(1) + " " + unit;
    },
    duration(s) {
      const d = Math.floor(s / 86400);
      const h = Math.floor((s % 86400) / 3600);
      const m = Math.floor((s % 3600) / 60);
      return (d ? `${d}d ` : "") + `${h}h ${m}m`;
    },
  },
};
</script>

<style scoped>
.sl-state { font-size: 18px; font-weight: 600; margin-bottom: 12px; }
.sl-good { color: #2ca02c; }
.sl-bad { color: #d62728; }
.sl-error { color: #d62728; }
.sl-muted { color: #888; font-weight: normal; }
.sl-small { font-size: 12px; margin-top: 12px; }
.sl-tiles { display: grid; grid-template-columns: repeat(auto-fill, minmax(150px, 1fr)); gap: 10px; }
.sl-tile { border: 1px solid #e3e3e3; border-radius: 6px; padding: 10px; }
.sl-tile-value { font-size: 20px; font-weight: 600; }
.sl-tile-label { font-size: 12px; color: #888; }
.sl-alerts { margin-top: 12px; }
.sl-chip { display: inline-block; background: #fdecea; color: #b71c1c; border-radius: 10px; padding: 2px 10px; margin: 2px; font-size: 12px; }
.sl-charts { display: grid; grid-template-columns: repeat(auto-fill, minmax(280px, 1fr)); gap: 16px; }
.sl-chart-title { font-size: 13px; font-weight: 600; margin-bottom: 4px; }
.sl-legend { font-weight: normal; margin-left: 8px; }
.sl-svg { width: 100%; height: 120px; border: 1px solid #e3e3e3; border-radius: 4px; }
.sl-grid { stroke: #eee; stroke-width: 1; vector-effect: non-scaling-stroke; }
.sl-axis { display: flex; justify-content: space-between; font-size: 11px; color: #888; }
.sl-table td { padding: 3px 16px 3px 0; }
.sl-actions { margin-top: 12px; display: flex; gap: 8px; }
.sl-map-row { display: flex; gap: 20px; align-items: flex-start; flex-wrap: wrap; }
.sl-map { width: 246px; height: 246px; image-rendering: pixelated; border-radius: 50%; }
.sl-sw { display: inline-block; width: 10px; height: 10px; margin: 0 4px 0 10px; border-radius: 2px; }
.sl-sw-empty { background: #f2f2f2; border: 1px solid #ccc; }
</style>
