class Sample
  def empty_rescue
    begin # want: code/empty-catch
      work
    rescue
    end
  end

  def empty_typed_rescue
    begin # want: code/empty-catch
      work
    rescue IOError
    end
  end

  def empty_rescue_before_ensure
    begin # want: code/empty-catch
      work
    rescue IOError
    ensure
      close
    end
  end

  def empty_bound_rescue
    begin
      work
    rescue IOError => e # want: code/empty-catch
    end
  end

  def handled_rescue
    begin
      work
    rescue IOError => e
      recover(e)
    end
  end

  def debug_print
    puts "here" # want: code/debug-logging
    logger.info("started")
  end

  def broad_rescue
    begin
      work
    rescue Exception => e # want: code/broad-except
      recover(e)
    end
  end

  def narrow_rescue
    begin
      work
    rescue ArgumentError => e
      recover(e)
    end
  end

  def sleep_to_synchronise
    sleep(0.5) # want: code/sleep-to-fix-race
  end
end
