// The Wheel page. Settings shown here always come from the wheel: a control
// sends its value and then shows whatever the wheel reports back.
function ffbeastWheel({ fields, maxTest }) {
  const byKey = Object.fromEntries(fields.map((f) => [f.key, f]));
  const one = (key, i = 0, label) => ({ id: `fw-${key}-${i}`, f: byKey[key], i, label: label || byKey[key].label });
  const all = (keys) => keys.map((k) => one(k));
  const many = (key, label) => Array.from({ length: byKey[key].count }, (_, i) => one(key, i, label(i)));
  const rest = (group, used) => fields.filter((f) => f.group === group && !used.includes(f.key)).map((f) => one(f.key));

  const game = ["game_constant", "game_periodic", "game_spring", "game_constant_direction"];
  const power = ["power_limit"], directions = ["encoder_direction", "force_direction"];
  const axis = ["axis_min", "axis_max", "axis_smoothing", "axis_button_low", "axis_button_high", "axis_invert"];
  const layout = {
    effects: [
      { title: "Feel", controls: rest("effects", game) },
      { title: "Forces from games", help: "Scales what games send. Test forces go through these too.", controls: all(game) },
    ],
    inputs: [
      { title: "Pins", help: "Pin changes work after saving and rebooting.", compact: true, controls: many("pin_mode", (i) => (i < 8 ? `Pin ${i + 1}` : `Encoder Z${i - 8}`)) },
      { title: "Buttons", help: "A button lights up while it is pressed.", compact: true, controls: many("button_mode", (i) => `Button ${i + 1}`) },
      { title: "SPI extension", controls: all(["extension_mode", "spi_mode", "spi_latch_mode", "spi_latch_delay", "spi_clock_pulse"]) },
      ...[0, 1, 2].map((i) => ({ title: `Analog axis ${i + 1}`, controls: axis.map((k) => one(k, i)) })),
    ],
    motor: [
      { title: "Power", controls: all(power) },
      { title: "Directions", directions: true, controls: all(["force_direction"]) },
      { title: "Motor setup", motor: true, help: "These depend on your motor, encoder and power supply. Wrong values can make the wheel move hard without warning.", controls: rest("motor", [...power, ...directions]) },
    ],
  };

  const GRAPH = 300; // samples, 10 s at 30 Hz
  const empty = { connected: false, problem: "", settings: null, unsaved: [], presets: [], test: null };

  return {
    v: empty, live: { angle: 0, torque: 0, buttons: [] },
    online: false, busy: false, error: "", stopError: "", notice: "",
    preset: "", tab: "effects", motor: false, drag: {}, asking: "save",
    maxTest, strength: Math.min(10, maxTest), graph: "", samples: [], renewing: null, starting: false, stops: 0,
    tabs: [{ id: "effects", label: "Effects" }, { id: "inputs", label: "Inputs" }, { id: "motor", label: "Motor" }],
    tests: [
      { kind: "left", label: "Push left" }, { kind: "right", label: "Push right" }, { kind: "spring", label: "Spring" },
      { kind: "vibration", label: "Vibration" }, { kind: "damping", label: "Damping" },
    ],

    init() {
      const es = new EventSource("events");
      es.onopen = () => (this.online = true);
      es.onerror = () => {
        this.online = false;
        // The browser gives up after an error page; loom answers with one
        // while the module restarts.
        if (es.readyState === EventSource.CLOSED) setTimeout(() => location.reload(), 2000);
      };
      es.addEventListener("view", (e) => {
        this.v = JSON.parse(e.data);
        if (!this.v.connected) this.motor = false;
        if (this.preset && !this.v.presets.includes(this.preset)) this.preset = "";
      });
      es.addEventListener("live", (e) => (this.live = JSON.parse(e.data)));
      setInterval(() => this.sample(), 33);
      document.addEventListener("visibilitychange", () => document.hidden && this.stopTest());
      window.addEventListener("pagehide", () => (this.starting || this.v.test) && navigator.sendBeacon("test/stop", "{}"));
    },

    sample() {
      if (document.hidden) return;
      this.samples.push(this.live.torque);
      if (this.samples.length > GRAPH) this.samples.shift();
      this.graph = this.samples.map((t, i) => `${i ? "L" : "M"}${i} ${(40 - t * 38).toFixed(1)}`).join("");
    },

    statusText() {
      if (!this.online) return "Connecting to loom…";
      if (this.v.connected) return `Connected, firmware ${this.v.firmware}`;
      return this.v.rebooting ? "Restarting…" : `Not connected: ${this.v.problem || "looking for the wheel…"}`;
    },

    async post(path, body = {}) {
      const r = await fetch(path, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) });
      const text = await r.text();
      let data;
      try { data = JSON.parse(text); } catch { throw new Error("The wheel module isn't answering. It may be restarting."); }
      if (!r.ok) throw new Error(data.error);
      return data;
    },
    async act(path, body, done) {
      this.busy = true;
      this.error = "";
      try {
        const res = await this.post(path, body);
        if (done) this.say(done);
        return res;
      } catch (e) {
        this.error = e.message;
      } finally {
        this.busy = false;
      }
    },
    say(text) {
      this.notice = text;
      clearTimeout(this.sayTimer);
      this.sayTimer = setTimeout(() => (this.notice = ""), 3000);
    },

    // Never waits for anything else, and can always be pressed again.
    async emergencyStop() {
      this.stops++;
      clearInterval(this.renewing);
      this.$refs.confirm.close();
      this.$refs.resume.close();
      try {
        await this.post("stop");
        this.stopError = "";
      } catch {
        this.stopError = "Couldn't stop the motor. Turn off the wheel's power supply now!";
      }
    },
    resume(full) { this.$refs.resume.close(); this.act("resume", { full }, "The motor is on"); },

    // Settings
    sections() { return layout[this.tab]; },
    value(c) { return this.v.settings?.[c.f.key][c.i]; },
    shown(c) { return this.drag[c.id] ?? this.value(c); },
    directionsChanged() { return directions.some((k) => this.v.unsaved.includes(k)); },
    off(c) {
      if (c.f.key === "force_direction") return this.v.locked || !this.v.stopped;
      return this.v.locked || (this.v.stopped && ["power_limit", "total_strength"].includes(c.f.key)) || (c.f.group === "motor" && c.f.key !== "power_limit" && !this.motor);
    },
    unsavedKey(c) { return c.f.count > 1 ? `${c.f.key}.${c.i}` : c.f.key; },
    isUnsaved(c) { return this.v.unsaved.includes(this.unsavedKey(c)); },
    unsavedIn(group) { return this.v.unsaved.filter((k) => byKey[k.split(".")[0]].group === group).length; },
    async commit(c, el) {
      const n = el.value === "" ? NaN : Number(el.value);
      const back = () => { delete this.drag[c.id]; el.value = this.value(c); };
      if (!Number.isInteger(n)) return back();
      this.drag[c.id] = n; // keep showing it until the wheel answers
      await this.act("set", { key: c.f.key, index: c.i, value: n, motor: this.motor });
      back();
    },
    unlockMotor() { this.motor = true; },

    // Presets
    async savePreset() {
      const name = (prompt("Save the Effects settings as:", this.preset) || "").trim();
      if (!name || (this.v.presets.includes(name) && !confirm(`Replace the preset "${name}"?`))) return;
      if (await this.act("presets/save", { name }, `Saved ${name}`)) setTimeout(() => (this.preset = name), 100);
    },
    deletePreset() {
      if (confirm(`Delete the preset "${this.preset}"?`)) this.act("presets/delete", { name: this.preset }, `Deleted ${this.preset}`);
    },

    // Test forces
    testBlocked() {
      if (this.v.locked) return "Allow changes for this firmware first.";
      if (this.v.stopped) return "The motor is off.";
      if (this.v.inGame) return "Close the game to test forces.";
      if (this.v.settings?.force_enabled[0] === 0) return "Forces are turned off in the motor setup.";
      return "";
    },
    testHelp() {
      if (this.v.test) return { spring: "Turn the wheel: it pulls back to the center.", damping: "Turn the wheel: it resists.", vibration: "The wheel vibrates." }[this.v.test.kind] || "Pushing for up to 2 seconds.";
      return "Hold the wheel loosely and close any game first. Tests stop by themselves.";
    },
    async startTest(kind) {
      const stops = this.stops;
      this.starting = true;
      const run = await this.act("test/start", { kind, strength: this.strength });
      this.starting = false;
      if (!run) return;
      // Stop may have been pressed, and even handled, before the start was.
      if (this.stops !== stops || document.hidden) return this.stopTest(true);
      clearInterval(this.renewing);
      this.renewing = setInterval(async () => {
        try {
          if ((await this.post("test/renew", { id: run.id })).running) return;
        } catch { /* it stops by itself */ }
        clearInterval(this.renewing);
      }, 500);
    },
    // always: send it even if no test seems to be running (the Stop button).
    stopTest(always = false) {
      this.stops++;
      clearInterval(this.renewing);
      if (always || this.starting || this.v.test) this.post("test/stop").catch((e) => (this.error = e.message));
    },

    ask(what) { this.asking = what; this.stopTest(); this.$refs.confirm.showModal(); },
  };
}
