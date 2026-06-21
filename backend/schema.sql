CREATE TABLE equipment (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  stock INTEGER NOT NULL CHECK (stock >= 0),
  available INTEGER NOT NULL CHECK (available >= 0),
  daily_rate NUMERIC(10,2) NOT NULL CHECK (daily_rate >= 0),
  replacement_fee NUMERIC(10,2) NOT NULL CHECK (replacement_fee >= 0)
);

CREATE TABLE rental_orders (
  id TEXT PRIMARY KEY,
  client_name TEXT NOT NULL,
  event_name TEXT NOT NULL,
  start_date DATE NOT NULL,
  end_date DATE NOT NULL,
  status TEXT NOT NULL CHECK (status IN ('reserved','outbound','returned','settled','canceled')),
  deposit NUMERIC(10,2) NOT NULL DEFAULT 0,
  transport_fee NUMERIC(10,2) NOT NULL DEFAULT 0,
  setup_fee NUMERIC(10,2) NOT NULL DEFAULT 0,
  discount NUMERIC(10,2) NOT NULL DEFAULT 0,
  damage_fee NUMERIC(10,2) NOT NULL DEFAULT 0,
  overdue_fee NUMERIC(10,2) NOT NULL DEFAULT 0,
  refund_amount NUMERIC(10,2) NOT NULL DEFAULT 0,
  payable_amount NUMERIC(10,2) NOT NULL DEFAULT 0,
  cancel_fee NUMERIC(10,2) NOT NULL DEFAULT 0,
  settlement_note TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);

CREATE TABLE rental_order_items (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  order_id TEXT NOT NULL REFERENCES rental_orders(id) ON DELETE CASCADE,
  equipment_id TEXT NOT NULL REFERENCES equipment(id),
  quantity INTEGER NOT NULL CHECK (quantity > 0),
  UNIQUE(order_id, equipment_id)
);

CREATE TABLE order_charge_lines (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  order_id TEXT NOT NULL REFERENCES rental_orders(id) ON DELETE CASCADE,
  label TEXT NOT NULL,
  amount NUMERIC(10,2) NOT NULL
);

CREATE TABLE order_events (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  order_id TEXT NOT NULL REFERENCES rental_orders(id) ON DELETE CASCADE,
  action TEXT NOT NULL,
  note TEXT NOT NULL,
  created_at TEXT NOT NULL
);

CREATE INDEX idx_rental_orders_status ON rental_orders(status);
CREATE INDEX idx_rental_orders_event_date ON rental_orders(start_date, end_date);
CREATE INDEX idx_order_events_order_time ON order_events(order_id, created_at);

INSERT INTO equipment (id, name, stock, available, daily_rate, replacement_fee) VALUES
('truss-01', '铝合金灯架套装', 18, 18, 320.00, 1800.00),
('beam-01', '光束灯', 30, 30, 180.00, 2600.00),
('audio-01', '线阵音响', 12, 12, 450.00, 5200.00),
('led-01', 'LED 屏模块', 60, 60, 90.00, 900.00);
