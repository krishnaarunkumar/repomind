class Report:
    def run(self):
        self.load()
        return self.render()

    def load(self):
        self.rows = [1, 2, 3]

    def render(self):
        return str(self.rows)
